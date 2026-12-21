// Package ledgerpg keeps factory ledgers in satelle-server's Postgres database
// (SPEC 22.4 decisions 1 to 4 and 8): one hash chain per factory in
// hub_events, and the sealed state at its head in hub_heads, written in one
// transaction that compares and appends on the factory's head. After each
// commit the append is announced with pg_notify, and a Listener on every
// server machine wakes the long polls waiting on that factory. Triggers keep
// the record append-only. The store never folds state from events: it keeps
// what the kernel computed, as the file store does.
package ledgerpg

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
)

// Channel is the pg_notify channel appends are announced on; a notice's
// payload is "<factory> <first> <last>", a wake-up, never data.
const Channel = "satelle_ledger"

// lockFactory is the class of the transaction-scoped advisory lock taken
// per factory before a commit (its object is hashtext(factory)), so two
// machines do not spend retries on one factory. The head compare is the
// guarantee; the lock only saves work.
const lockFactory int32 = 0x5a7e11e0

// lockTransaction is the class of the transaction-scoped advisory lock a
// factory transaction holds from load to commit (Store.Serialize; its object
// is hashtext(factory)), in a database transaction of its own that does
// nothing else. It differs from lockFactory, which the commit takes on
// another connection of the same process.
const lockTransaction int32 = 0x5a7e11e1

// lockIdle ends the lock's transaction when it has been idle that long: a
// machine that stops answering (frozen, or gone without closing its
// connection) holds a factory's lock at most that long. A machine running a
// command keeps the transaction busy every lockIdle/3, so no command,
// however long, loses its lock to the limit.
var lockIdle = 30 * time.Second

// opTimeout bounds one store operation against the database.
const opTimeout = 30 * time.Second

// migrations are the ledger schema's versions, in order: version i+1 is
// migrations[i]. Never edit one that has shipped; append another.
var migrations = []string{
	// 1: factories, their events, the head row with the sealed state at the
	// head, the blob index, and the triggers that keep the record
	// append-only and every head an event of its chain.
	`CREATE TABLE hub_factories (
		factory       text PRIMARY KEY CHECK (factory <> ''),
		name          text NOT NULL,
		schema        integer NOT NULL,
		created       timestamptz NOT NULL DEFAULT now(),
		archived      boolean NOT NULL DEFAULT false,
		verified_seq  bigint NOT NULL DEFAULT 0,
		verified_hash text NOT NULL DEFAULT ''
	);
	CREATE TABLE hub_events (
		factory    text NOT NULL REFERENCES hub_factories (factory),
		seq        bigint NOT NULL CHECK (seq > 0),
		hash       text NOT NULL,
		prev_hash  text NOT NULL,
		at         text NOT NULL,
		actor      text NOT NULL,
		actor_kind text NOT NULL,
		session    text NOT NULL,
		host       text NOT NULL,
		operation  text NOT NULL,
		item       text NOT NULL,
		event      bytea NOT NULL,
		PRIMARY KEY (factory, seq),
		UNIQUE (factory, prev_hash),
		UNIQUE (factory, hash)
	);
	CREATE TABLE hub_heads (
		factory text PRIMARY KEY REFERENCES hub_factories (factory),
		seq     bigint NOT NULL,
		hash    text NOT NULL,
		state   bytea NOT NULL,
		FOREIGN KEY (factory, seq) REFERENCES hub_events (factory, seq)
	);
	CREATE TABLE hub_blobs (
		factory text NOT NULL REFERENCES hub_factories (factory),
		sha256  text NOT NULL,
		size    bigint NOT NULL,
		stored  timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (factory, sha256)
	);
	CREATE FUNCTION hub_events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		RAISE EXCEPTION 'hub_events is append-only: % refused', TG_OP;
	END $$;
	CREATE TRIGGER hub_events_append_only BEFORE UPDATE OR DELETE ON hub_events
		FOR EACH ROW EXECUTE FUNCTION hub_events_append_only();
	CREATE TRIGGER hub_events_no_truncate BEFORE TRUNCATE ON hub_events
		FOR EACH STATEMENT EXECUTE FUNCTION hub_events_append_only();
	CREATE FUNCTION hub_events_chain() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF NEW.seq = 1 THEN
			IF NEW.prev_hash <> '' THEN
				RAISE EXCEPTION 'hub_events: event 1 of factory % names a previous event', NEW.factory;
			END IF;
		ELSIF NOT EXISTS (SELECT 1 FROM hub_events
				WHERE factory = NEW.factory AND seq = NEW.seq - 1 AND hash = NEW.prev_hash) THEN
			RAISE EXCEPTION 'hub_events: event % of factory % does not continue its chain', NEW.seq, NEW.factory;
		END IF;
		RETURN NEW;
	END $$;
	CREATE TRIGGER hub_events_chain BEFORE INSERT ON hub_events
		FOR EACH ROW EXECUTE FUNCTION hub_events_chain();
	CREATE FUNCTION hub_heads_move() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		IF TG_OP = 'DELETE' THEN
			RAISE EXCEPTION 'hub_heads: the head of factory % is never deleted', OLD.factory;
		END IF;
		IF TG_OP = 'UPDATE' AND (NEW.factory <> OLD.factory OR NEW.seq <= OLD.seq) THEN
			RAISE EXCEPTION 'hub_heads: the head of factory % only moves to a higher sequence', OLD.factory;
		END IF;
		IF NOT EXISTS (SELECT 1 FROM hub_events
				WHERE factory = NEW.factory AND seq = NEW.seq AND hash = NEW.hash) THEN
			RAISE EXCEPTION 'hub_heads: head % of factory % is not an event of its chain', NEW.seq, NEW.factory;
		END IF;
		RETURN NEW;
	END $$;
	CREATE TRIGGER hub_heads_move BEFORE INSERT OR UPDATE OR DELETE ON hub_heads
		FOR EACH ROW EXECUTE FUNCTION hub_heads_move();
	CREATE TRIGGER hub_heads_no_truncate BEFORE TRUNCATE ON hub_heads
		FOR EACH STATEMENT EXECUTE FUNCTION hub_events_append_only();`,
	observationsMigration,
	commandsMigration,
	expiriesMigration,
	itemsMigration,
	changesMigration,
}

// SchemaVersion is the ledger schema version this build migrates to.
func SchemaVersion() int { return len(migrations) }

// DB is satelle-server's ledger database: a connection pool and the URL its
// errors are redacted against.
type DB struct {
	pool *pgxpool.Pool
	url  string
	logf func(format string, args ...any)
	// quiet commits without pg_notify (tests: a missed notice).
	quiet bool
	// audit is how often a commit also checks its whole state, every item
	// re-encoded against its manifest entry, besides the items its
	// transaction touched: one commit in audit (0: never, 1: every commit).
	// A commit that fails it is refused, logged and counted
	// (Store.AuditMismatches), and the next command reloads: a write the
	// transaction did not name or mark is never silent. A commit otherwise
	// costs the items it changed, not the state.
	audit int
}

// DefaultAudit is the audit every database starts with: one commit in 20.
// The server takes it from SATELLE_SERVER_LEDGER_AUDIT_EVERY when set
// (SetAudit); tests audit every commit by setting it to 1.
const DefaultAudit = 20

// SetAudit sets how often a commit checks its whole state: one commit in
// every (0: never, 1: every commit). Set it before the stores commit.
func (db *DB) SetAudit(every int) { db.audit = max(every, 0) }

// Open connects to the database at connURL and applies the ledger schema
// migrations it lacks, in one transaction under the advisory lock the
// sign-in schema migrates under (auth.MigrationLock). Its errors never carry
// the URL's password; logf, when set, is told what the migration did.
func Open(ctx context.Context, connURL string, logf func(format string, args ...any), configure ...func(*pgxpool.Config)) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(connURL)
	if err != nil {
		return nil, errors.New("not a valid Postgres connection URL")
	}
	for _, c := range configure {
		c(cfg)
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	db := &DB{url: connURL, logf: logf, audit: DefaultAudit}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, db.fail("cannot connect to Postgres", err)
	}
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	if err := pool.Ping(c); err != nil {
		pool.Close()
		return nil, db.fail("cannot connect to Postgres", err)
	}
	from, err := migrate(c, pool)
	if err != nil {
		pool.Close()
		return nil, db.fail("cannot migrate the ledger schema", err)
	}
	db.pool = pool
	if err := db.splitHeads(ctx); err != nil {
		pool.Close()
		return nil, db.fail("cannot move the ledger's states into item rows", err)
	}
	if from == len(migrations) {
		logf("ledger in Postgres: schema at version %d", from)
	} else {
		logf("ledger in Postgres: schema migrated from version %d to %d", from, len(migrations))
	}
	db.pool = pool
	return db, nil
}

// Close releases the pool.
func (db *DB) Close() { db.pool.Close() }

// fail is err with what it was doing, the URL's password redacted.
func (db *DB) fail(what string, err error) error {
	return fmt.Errorf("%s: %s", what, auth.Redact(err.Error(), db.url))
}

func migrate(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, auth.MigrationLock); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS ledger_migrations (
		version integer PRIMARY KEY,
		applied timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return 0, err
	}
	var have int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM ledger_migrations`).Scan(&have); err != nil {
		return 0, err
	}
	if have > len(migrations) {
		return have, fmt.Errorf("the database's ledger schema is at version %d, newer than this satelle-server's %d", have, len(migrations))
	}
	for v := have + 1; v <= len(migrations); v++ {
		if _, err := tx.Exec(ctx, migrations[v-1]); err != nil {
			return have, fmt.Errorf("migration %d: %w", v, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_migrations (version) VALUES ($1)`, v); err != nil {
			return have, err
		}
	}
	return have, tx.Commit(ctx)
}

// Factory is a factory's row in hub_factories.
type Factory struct {
	ID, Name string
	Archived bool
}

// Factories lists the database's factories that are not archived, oldest
// first.
func (db *DB) Factories(ctx context.Context) ([]Factory, error) {
	rows, err := db.pool.Query(ctx, `SELECT factory, name, archived FROM hub_factories WHERE NOT archived ORDER BY created, factory`)
	if err != nil {
		return nil, db.fail("list factories", err)
	}
	defer rows.Close()
	var out []Factory
	for rows.Next() {
		var f Factory
		if err := rows.Scan(&f.ID, &f.Name, &f.Archived); err != nil {
			return nil, db.fail("list factories", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, db.fail("list factories", err)
	}
	return out, nil
}

// Store is one factory's ledger in the database, a factory.LedgerStore.
// A store made for no factory yet ("") is bound to the hub ID of the
// genesis state it commits.
type Store struct {
	db *DB

	// serial orders this process's transactions on the factory, so that
	// at most one of its connections waits on the advisory lock. It is a
	// channel so that a request whose client has gone stops waiting for it.
	serialOnce sync.Once
	serial     chan struct{}
	line       line

	mu      sync.Mutex
	id      string
	checked bool  // the chain and the state were verified on first load
	broken  error // the first load found them altered: every read and write refuses

	stateBytes atomic.Int64
	sizes      stateSizes
	lastWrite  atomic.Int64 // bytes of state (header and item rows) the last commit wrote
	commits    atomic.Int64 // commits checked, counting toward the next audit
	mismatches atomic.Int64 // commits the whole-state audit refused
	// noops counts the no-op commands toward the next sampled check of
	// their held state; noopMismatches the ones that check refused.
	noops          atomic.Int64
	noopMismatches atomic.Int64

	expiries expiryCache
	only     atomic.Bool // OnlyFactory
}

func (s *Store) StateBytes() int64 { return s.stateBytes.Load() }

// AuditMismatches counts the commits this process's whole-state audit
// refused: an item written without its transaction naming or marking it.
// Anything above zero is a kernel bug to alert on.
func (s *Store) AuditMismatches() int64 { return s.mismatches.Load() }

// audited reports whether this commit is one the whole-state audit checks.
func (s *Store) audited() bool {
	every := int64(s.db.audit)
	return every > 0 && s.commits.Add(1)%every == 0
}

// AuditNoop reports whether this no-op command's held state is one the
// whole-state audit digests again (factory.NoopAuditor): at the commit
// audit's rate, on a counter of its own.
func (s *Store) AuditNoop() bool {
	every := int64(s.db.audit)
	return every > 0 && s.noops.Add(1)%every == 0
}

// NoopMismatch counts a no-op command the audit refused: its held state no
// longer matched the manifest.
func (s *Store) NoopMismatch() { s.noopMismatches.Add(1) }

// NoopMismatches counts the no-op commands this process's audit refused.
func (s *Store) NoopMismatches() int64 { return s.noopMismatches.Load() }

// Store is the ledger of factory id; "" for a factory its first commit
// creates.
func (db *DB) Store(id string) *Store { return &Store{db: db, id: id} }

// Adopt binds a store opened before the database held a factory to the
// factory another machine has since created, the oldest when there are
// several (the server's default rule), and reports whether it is bound
// (sto_c1a132a7).
func (s *Store) Adopt() (bool, error) {
	if s.ID() != "" {
		return true, nil
	}
	c, cancel := ctx()
	defer cancel()
	factories, err := s.db.Factories(c)
	if err != nil || len(factories) == 0 {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == "" {
		s.id, s.checked, s.broken = factories[0].ID, false, nil
	}
	return true, nil
}

// Rebind moves a store bound to a factory a seed has since archived,
// through another machine, to the factory that seed created: the live
// factory whose hub.seeded event names the archived one (sto_c1a132a7).
// Each store follows its own factory, so a database holding several
// rebinds only the stores of the replaced one. It reports whether the store
// moved; the caller drops what it cached of the archived factory.
func (s *Store) Rebind() (bool, error) {
	id := s.ID()
	if id == "" {
		return false, nil
	}
	c, cancel := ctx()
	defer cancel()
	var archived bool
	if err := s.db.pool.QueryRow(c, `SELECT archived FROM hub_factories WHERE factory = $1`, id).Scan(&archived); err != nil || !archived {
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		return false, err
	}
	next, err := s.db.replacement(c, id)
	if err != nil || next == "" {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id != id {
		return false, nil
	}
	s.id, s.checked, s.broken = next, false, nil
	s.expiries.mu.Lock()
	s.expiries.rows = nil
	s.expiries.mu.Unlock()
	return true, nil
}

// replacement is the factory a seed put in archived's place, following a
// seed that was itself replaced; "" when none is recorded. When several
// seeds name the same factory (none should), the newest wins: the latest
// created factory, then the greatest hub ID, so every machine picks the
// same one.
func (db *DB) replacement(c context.Context, archived string) (string, error) {
	for range 8 {
		rows, err := db.pool.Query(c, `SELECT e.factory, f.archived, e.event FROM hub_events e JOIN hub_factories f USING (factory) WHERE e.operation = $1 ORDER BY f.created DESC, e.factory DESC`, factory.OpHubSeeded)
		if err != nil {
			return "", err
		}
		next, gone := "", false
		for rows.Next() {
			var id string
			var old bool
			var raw []byte
			if err := rows.Scan(&id, &old, &raw); err != nil {
				rows.Close()
				return "", err
			}
			var e factory.Event
			var named factory.Seeded
			if next != "" || json.Unmarshal(raw, &e) != nil || json.Unmarshal([]byte(e.Evidence), &named) != nil || named.Hub != archived {
				continue
			}
			next, gone = id, old
		}
		rows.Close()
		if err := rows.Err(); err != nil || next == "" || !gone {
			return next, err
		}
		archived = next
	}
	return "", fmt.Errorf("factory %s: more than 8 seeds replaced one another", archived)
}

// Archived is which of ids the database has archived (a seed replaced it).
func (db *DB) Archived(ctx context.Context, ids []string) ([]string, error) {
	rows, err := db.pool.Query(ctx, `SELECT factory FROM hub_factories WHERE archived AND factory = ANY($1) ORDER BY factory`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// OnlyFactory makes the store's genesis refuse a database that already
// holds a live factory, under one lock for every machine: two machines
// initialising an empty database at once create one ledger, and the other
// adopts it (sto_c1a132a7). The server serves one factory until factories
// are addressed by path.
func (s *Store) OnlyFactory() { s.only.Store(true) }

// ErrFactoryExists refuses an init on a database another machine has
// already given its factory.
var ErrFactoryExists = errors.New("the database already holds this server's factory")

// ID is the factory the store is bound to ("" before its genesis commit).
func (s *Store) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// ErrNoLedger is a store whose factory has no ledger in the database.
var ErrNoLedger = errors.New("ledgerpg: the factory has no ledger in the database")

func ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), opTimeout)
}

// ctxOf bounds one store operation for a request: it ends with the request
// (its client gone, or its deadline passed) or after opTimeout.
func ctxOf(req context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(req, opTimeout)
}

// ready returns the factory id once the store is bound and its first load
// verified, or the integrity failure that refuses the factory.
func (s *Store) ready() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == "" {
		return "", ErrNoLedger
	}
	if s.broken != nil {
		return "", s.broken
	}
	if !s.checked {
		if err := s.verify(); err != nil {
			return "", s.refuseLocked(err)
		}
		s.checked = true
	}
	return s.id, nil
}

// refuse turns an integrity failure into the factory's refusal, kept for
// the life of the process: every later read and write answers it.
func (s *Store) refuse(err error) error {
	if !errors.Is(err, ErrAltered) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refuseLocked(err)
}

func (s *Store) refuseLocked(err error) error {
	if !errors.Is(err, ErrAltered) {
		return err
	}
	if s.broken == nil {
		s.broken = fmt.Errorf("factory %s refuses writes: its ledger in Postgres failed verification on load: %w; run satelle doctor --fix against it", s.id, err)
	}
	return s.broken
}

// ErrAltered marks a ledger that failed verification (a chain or a state
// changed in the database by other means), as opposed to an unreachable
// database. The factory's refusal wraps it.
var ErrAltered = errors.New("ledger altered")

type integrity struct{ msg string }

func (e integrity) Error() string        { return e.msg }
func (e integrity) Is(target error) bool { return target == ErrAltered }

func altered(format string, args ...any) error { return integrity{fmt.Sprintf(format, args...)} }

// verify checks, on the first load of the factory by this process, the
// chain from hub_factories' last verified sequence to the head, and the
// head row's state against its seal and its head (SPEC 22.4 decision 4);
// then it records the head as verified. Called with s.mu held.
func (s *Store) verify() error {
	c, cancel := ctx()
	defer cancel()
	var from factory.Head
	var archived bool
	err := s.db.pool.QueryRow(c, `SELECT verified_seq, verified_hash, archived FROM hub_factories WHERE factory = $1`, s.id).
		Scan(&from.Seq, &from.Hash, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoLedger
	}
	if err != nil {
		return s.db.fail("load factory "+s.id, err)
	}
	if archived {
		return fmt.Errorf("factory %s is archived", s.id)
	}
	head, state, err := s.loadHead(c, s.id)
	if err != nil {
		return err
	}
	if head.Seq < from.Seq {
		return altered("the head %d is behind the last verified sequence %d", head.Seq, from.Seq)
	}
	if from.Seq > 0 {
		var hash string
		err := s.db.pool.QueryRow(c, `SELECT hash FROM hub_events WHERE factory = $1 AND seq = $2`, s.id, from.Seq).Scan(&hash)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return s.db.fail("load factory "+s.id, err)
		}
		if hash != from.Hash {
			return altered("event %d no longer carries the hash verified at it", from.Seq)
		}
	}
	var events []factory.Event
	if head.Seq > from.Seq { // never a limit of 0, which reads past the head
		if events, err = s.readEvents(c, s.id, from.Seq, int(head.Seq-from.Seq)); err != nil {
			return err
		}
	}
	if err := factory.VerifyOnto(from, events); err != nil {
		return altered("%v", err)
	}
	if got := factory.HeadOf(append([]factory.Event{{Sequence: from.Seq, Hash: from.Hash}}, events...)); got != head {
		return altered("the chain ends at %d %s, the head row names %d %s", got.Seq, got.Hash, head.Seq, head.Hash)
	}
	if err := factory.CheckSealed(head, state); err != nil {
		return altered("%v", err)
	}
	if _, err := s.db.pool.Exec(c, `UPDATE hub_factories SET verified_seq = $2, verified_hash = $3 WHERE factory = $1 AND verified_seq < $2`,
		s.id, head.Seq, head.Hash); err != nil {
		return s.db.fail("record the verified head of "+s.id, err)
	}
	return nil
}

// Serialize runs fn, a whole factory transaction, under a per-factory
// advisory lock held by a database transaction of its own (SPEC 22.4
// decision 2, sto_c1a132a7): writers on every machine wait for one another
// instead of spending retries, and the lock ends with that transaction. A
// store before its genesis runs fn unlocked.
func (s *Store) Serialize(fn func() error) error {
	return s.SerializeContext(context.Background(), fn)
}

// SerializeContext is Serialize for a request (factory.SerializedContext):
// a command whose request has ended (its client gone, or its deadline
// passed) is dropped before it takes the factory's lock, in this process or
// in the database, and is not run; a command whose expected wait in this
// process's line is longer than its request's deadline is refused at once
// with a *factory.ShedError naming when to retry.
func (s *Store) SerializeContext(req context.Context, fn func() error) error {
	id, err := s.ready()
	if errors.Is(err, ErrNoLedger) {
		if err := req.Err(); err != nil {
			return err
		}
		return fn()
	}
	if err != nil {
		return err
	}
	if err := req.Err(); err != nil {
		return err
	}
	wait, ok := s.line.join(req, time.Now())
	if !ok {
		return &factory.ShedError{RetryAfter: wait}
	}
	defer s.line.leave()
	s.serialOnce.Do(func() { s.serial = make(chan struct{}, 1) })
	select {
	case s.serial <- struct{}{}:
	case <-req.Done():
		return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: req.Err()}
	}
	defer func() { <-s.serial }()
	if err := req.Err(); err != nil {
		return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: err}
	}
	c, cancel := ctxOf(req)
	defer cancel()
	// The factory's writer is a transaction, not a session or a process
	// (sto_c1a132a7): the lock is transaction-scoped, held by a transaction
	// open from load to commit and rolled back after, so it ends with the
	// transaction however this machine ends (killed, its connection lost, or
	// idle past lockIdle) and passes a transaction-mode pooler. The commit's
	// own head row lock and compare (commit) stay the guarantee: a machine
	// whose lock ended under it is refused as stale, never forks the chain.
	lock, err := s.db.pool.Begin(c)
	if err != nil {
		if rerr := req.Err(); rerr != nil {
			return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: rerr}
		}
		return s.db.fail("lock factory "+id, err)
	}
	defer func() {
		c, cancel := ctx()
		defer cancel()
		lock.Rollback(c)
	}()
	if _, err := lock.Exec(c, `SELECT set_config('idle_in_transaction_session_timeout', $1, true)`, strconv.FormatInt(lockIdle.Milliseconds(), 10)); err != nil {
		if rerr := req.Err(); rerr != nil {
			return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: rerr}
		}
		return s.db.fail("lock factory "+id, err)
	}
	if _, err := lock.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockTransaction, id); err != nil {
		if rerr := req.Err(); rerr != nil {
			// The wait was cancelled with the request: rolling back the
			// transaction drops whatever it was granted.
			return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: rerr}
		}
		return s.db.fail("lock factory "+id, err)
	}
	if err := req.Err(); err != nil {
		// The client went, or its deadline passed, while this command
		// waited for another machine's transaction: nobody waits for it.
		return &factory.ShedError{RetryAfter: s.line.retryAfter(), Err: err}
	}
	// The lock's transaction is kept from idling out while fn runs, however
	// long: lockIdle ends it only for a machine that stopped answering.
	alive, beat := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(beat)
		tick := time.NewTicker(lockIdle / 3)
		defer tick.Stop()
		for {
			select {
			case <-alive:
				return
			case <-tick.C:
				c, cancel := ctx()
				_, _ = lock.Exec(c, `SELECT 1`)
				cancel()
			}
		}
	}()
	defer func() { close(alive); <-beat }()
	start := time.Now()
	defer func() { s.line.held(time.Since(start)) }()
	return fn()
}

func (s *Store) HeadMovesWithState() bool { return true }

func (s *Store) ProbeHead() (factory.Head, error) {
	id, err := s.ready()
	if err != nil {
		return factory.Head{}, err
	}
	c, cancel := ctx()
	defer cancel()
	var head factory.Head
	err = s.db.pool.QueryRow(c, `SELECT seq, hash FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return factory.Head{}, ErrNoLedger
	}
	if err != nil {
		return factory.Head{}, s.db.fail("probe the head of "+id, err)
	}
	return head, nil
}

func (s *Store) LoadHead() (factory.Head, *factory.State, error) {
	id, err := s.ready()
	if err != nil {
		return factory.Head{}, nil, err
	}
	c, cancel := ctx()
	defer cancel()
	head, state, err := s.loadHead(c, id)
	return head, state, s.refuse(err)
}

func (s *Store) loadHead(c context.Context, id string) (factory.Head, *factory.State, error) {
	return s.loadRows(c, id)
}

func (s *Store) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	id, err := s.ready()
	if err != nil {
		return nil, err
	}
	c, cancel := ctx()
	defer cancel()
	var seq uint64
	err = s.db.pool.QueryRow(c, `SELECT seq FROM hub_heads WHERE factory = $1`, id).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoLedger
	}
	if err != nil {
		return nil, s.db.fail("read the events of "+id, err)
	}
	if after > seq {
		return nil, fmt.Errorf("ledger: no events after %d: the head is at %d", after, seq)
	}
	events, err := s.readEvents(c, id, after, limit)
	return events, s.refuse(err)
}

// readEvents reads the events after sequence after, at most limit (<= 0:
// all), each checked against its row's sequence and hash and its content
// against its hash: a record changed in the database is refused as it is
// read, wherever it lies in the chain.
func (s *Store) readEvents(c context.Context, id string, after uint64, limit int) ([]factory.Event, error) {
	var lim any
	if limit > 0 {
		lim = limit
	}
	rows, err := s.db.pool.Query(c, `SELECT seq, hash, event FROM hub_events WHERE factory = $1 AND seq > $2 ORDER BY seq LIMIT $3`, id, after, lim)
	if err != nil {
		return nil, s.db.fail("read the events of "+id, err)
	}
	defer rows.Close()
	var out []factory.Event
	for rows.Next() {
		var seq uint64
		var hash string
		var body []byte
		if err := rows.Scan(&seq, &hash, &body); err != nil {
			return nil, s.db.fail("read the events of "+id, err)
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		var e factory.Event
		if err := dec.Decode(&e); err != nil {
			return nil, altered("event %d: %v", seq, err)
		}
		if e.Sequence != seq || e.Hash != hash {
			return nil, altered("event %d: its row and its record differ", seq)
		}
		if e.Hash != ledger.HashOf(e) {
			return nil, altered("event %d: its record does not match its hash", seq)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, s.db.fail("read the events of "+id, err)
	}
	return out, nil
}

// Commit appends events after expected and replaces the head row's
// sequence, hash and state in one transaction, only where the head row
// still holds expected; otherwise nothing is written and it returns
// factory.ErrStaleHead. A zero expected head creates the factory, named by
// the state's hub ID. After commit the append is announced on Channel.
func (s *Store) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	return s.commitThen(expected, events, state, nil)
}

func (s *Store) commitThen(expected factory.Head, events []factory.Event, state *factory.State, then func(context.Context, pgx.Tx, string) error) error {
	rows, err := factory.EncodeRows(expected, events, state)
	if err == nil && !rows.All && s.audited() {
		if _, err = factory.EncodeCommit(expected, events, state); err != nil {
			s.mismatches.Add(1)
			err = fmt.Errorf("the whole-state audit: %w", err)
		}
	}
	if err != nil {
		command := "no event"
		if len(events) > 0 {
			ops := make([]string, len(events))
			for i, e := range events {
				ops[i] = e.Operation
			}
			command = strings.Join(ops, ", ")
		}
		factoryID := s.ID()
		if state != nil {
			factoryID = cmp.Or(factoryID, state.HubID)
		}
		s.db.logf("ledger: refused a commit to factory %s by the command (%s): %v", factoryID, command, err)
		return err
	}
	if len(events) == 0 {
		// The head row moves only with an event (the hub_heads trigger).
		return errors.New("commit: the state at a head changes only with an event")
	}
	genesis := expected == factory.Head{}
	var id string
	if genesis {
		if state.HubID == "" {
			return errors.New("commit: a factory's genesis state carries its hub ID")
		}
		s.mu.Lock()
		bound := s.id
		s.mu.Unlock()
		if bound != "" && bound != state.HubID {
			return fmt.Errorf("commit: the store holds factory %s, the genesis is %s", bound, state.HubID)
		}
		id = state.HubID
	} else if id, err = s.ready(); err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	var after func(pgx.Tx) error
	if then != nil {
		after = func(tx pgx.Tx) error { return then(c, tx, id) }
	}
	err = s.commit(c, id, genesis, expected, events, rows, state, nil, after)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation: another append won
		return factory.ErrStaleHead
	}
	if err != nil {
		if errors.Is(err, factory.ErrStaleHead) || errors.Is(err, ErrFactoryExists) {
			return err
		}
		return s.db.fail("commit to factory "+id, err)
	}
	s.stateBytes.Store(s.sizes.apply(rows))
	s.lastWrite.Store(int64(rows.Bytes()))
	if genesis {
		s.mu.Lock()
		if s.id == "" {
			s.id = id
		}
		s.mu.Unlock()
	}
	return nil
}

func (s *Store) commit(c context.Context, id string, genesis bool, expected factory.Head, events []factory.Event, rows *factory.Rows, state *factory.State, first, then func(pgx.Tx) error) error {
	tx, err := s.db.pool.Begin(c)
	if err != nil {
		return err
	}
	defer tx.Rollback(c)
	if first != nil {
		if err := first(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockFactory, id); err != nil {
		return err
	}
	if !genesis {
		var archived bool
		err := tx.QueryRow(c, `SELECT archived FROM hub_factories WHERE factory = $1`, id).Scan(&archived)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoLedger
		}
		if err != nil {
			return err
		}
		if archived {
			return fmt.Errorf("factory %s is archived: %w", id, ErrArchived)
		}
	}
	if genesis && first == nil && s.only.Load() {
		if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext(''))`, lockFactory); err != nil {
			return err
		}
		var other string
		err := tx.QueryRow(c, `SELECT factory FROM hub_factories WHERE NOT archived LIMIT 1`).Scan(&other)
		if err == nil {
			return fmt.Errorf("%w: factory %s", ErrFactoryExists, other)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	if genesis {
		tag, err := tx.Exec(c, `INSERT INTO hub_factories (factory, name, schema) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			id, nameOf(state, events), state.Schema)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("factory %s already exists: %w", id, factory.ErrStaleHead)
		}
	} else {
		var head factory.Head
		var whole bool
		err := tx.QueryRow(c, `SELECT seq, hash, length(state) > 0 FROM hub_heads WHERE factory = $1 FOR UPDATE`, id).Scan(&head.Seq, &head.Hash, &whole)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoLedger
		}
		if err != nil {
			return err
		}
		if head != expected {
			return factory.ErrStaleHead
		}
		// A head an earlier layout wrote whole moves into rows first, so
		// that the items this commit changed land beside the others.
		if whole && !rows.All {
			if _, err := splitHead(c, tx, id); err != nil {
				return err
			}
		}
	}
	batch := &pgx.Batch{}
	for _, e := range events {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		batch.Queue(`INSERT INTO hub_events (factory, seq, hash, prev_hash, at, actor, actor_kind, session, host, operation, item, event)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			id, e.Sequence, e.Hash, e.Prev, e.At, e.Actor, e.ActorKind, e.Session, e.Host, e.Operation, e.Subject, raw)
	}
	last := events[len(events)-1]
	if genesis {
		batch.Queue(`INSERT INTO hub_heads (factory, seq, hash, state, header) VALUES ($1, $2, $3, ''::bytea, $4)`, id, last.Sequence, last.Hash, rows.Header)
	} else {
		batch.Queue(`UPDATE hub_heads SET seq = $2, hash = $3, state = ''::bytea, header = $4 WHERE factory = $1 AND seq = $5 AND hash = $6`,
			id, last.Sequence, last.Hash, rows.Header, expected.Seq, expected.Hash)
	}
	writes := queueRows(batch, id, expected, last.Sequence, rows)
	if !s.db.quiet {
		batch.Queue(`SELECT pg_notify($1, $2)`, Channel, id+" "+strconv.FormatUint(events[0].Sequence, 10)+" "+strconv.FormatUint(last.Sequence, 10))
	}
	results := tx.SendBatch(c, batch)
	for range events {
		if _, err := results.Exec(); err != nil {
			results.Close()
			return err
		}
	}
	tag, err := results.Exec()
	if err == nil && tag.RowsAffected() != 1 {
		err = factory.ErrStaleHead
	}
	for i := 0; err == nil && i < writes; i++ {
		_, err = results.Exec()
	}
	if err == nil && !s.db.quiet {
		_, err = results.Exec()
	}
	if closeErr := results.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if then != nil {
		if err := then(tx); err != nil {
			return err
		}
	}
	return tx.Commit(c)
}

// nameOf is a factory's name: its configured name, else the subject of its
// init event.
func nameOf(s *factory.State, events []factory.Event) string {
	if s.Config.Name != "" {
		return s.Config.Name
	}
	for _, e := range events {
		if e.Operation == "init" {
			return e.Subject
		}
	}
	return ""
}

var ErrArchived = errors.New("ledgerpg: the factory is archived")

func (s *Store) ReplaceBlank(blank factory.Head, kept []string, seeded *factory.State, blobs []blobstore.Blob) error {
	id, err := s.ready()
	if err != nil {
		return err
	}
	events := seeded.Events
	sealed := *seeded
	sealed.Events = nil
	if err := factory.CheckCommit(factory.Head{}, events, &sealed); err != nil {
		return err
	}
	next := seeded.HubID
	if next == "" || next == id {
		return fmt.Errorf("the seed's hub ID %q cannot replace factory %s", next, id)
	}
	rows, err := factory.SplitState(&sealed)
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	archive := func(tx pgx.Tx) error {
		if _, err := tx.Exec(c, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockFactory, id); err != nil {
			return err
		}
		var head factory.Head
		if err := tx.QueryRow(c, `SELECT seq, hash FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash); err != nil {
			return err
		}
		if head != blank {
			return factory.ErrStaleHead
		}
		keep := make([]string, len(kept))
		for i, sum := range kept {
			if !blobstore.Valid(sum) {
				return blobstore.ErrInvalid
			}
			keep[i] = blobstore.Hex(sum)
		}
		var stray string
		err := tx.QueryRow(c, `SELECT sha256 FROM hub_blobs WHERE factory = $1 AND NOT (sha256 = ANY($2)) LIMIT 1`, id, keep).Scan(&stray)
		switch {
		case err == nil:
			return fmt.Errorf("factory %s: %w: sha256:%s", id, factory.ErrBlankHoldsBlobs, stray)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		tag, err := tx.Exec(c, `UPDATE hub_factories SET archived = true WHERE factory = $1 AND NOT archived`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("factory %s: %w", id, ErrArchived)
		}
		return nil
	}
	index := func(tx pgx.Tx) error {
		for _, b := range blobs {
			if !blobstore.Valid(b.Digest) {
				return blobstore.ErrInvalid
			}
			if _, err := tx.Exec(c, `INSERT INTO hub_blobs (factory, sha256, size) VALUES ($1, $2, $3) ON CONFLICT (factory, sha256) DO NOTHING`,
				next, blobstore.Hex(b.Digest), b.Size); err != nil {
				return err
			}
		}
		return nil
	}
	err = s.commit(c, next, true, factory.Head{}, events, rows, &sealed, archive, index)
	if errors.Is(err, factory.ErrStaleHead) || errors.Is(err, ErrArchived) || errors.Is(err, factory.ErrBlankHoldsBlobs) || errors.Is(err, blobstore.ErrInvalid) {
		return err
	}
	if err != nil {
		return s.db.fail("replace factory "+id, err)
	}
	s.mu.Lock()
	s.id, s.checked, s.broken = next, false, nil
	s.mu.Unlock()
	return nil
}
