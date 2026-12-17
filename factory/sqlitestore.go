package factory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/ledger"
	_ "modernc.org/sqlite" // pure Go: satelle builds with CGO_ENABLED=0
)

// LedgerDB is the SQLite ledger of a factory runtime (SPEC 22.4 decision 6
// as amended): the events, one per row, and the sealed state at their head
// in one row, so that a command writes its events and the state, never the
// whole history.
const LedgerDB = "ledger.db"

// sqliteLayout is the version of the tables below (PRAGMA user_version).
const sqliteLayout = 1

// The record is append-only (SPEC 22.4 decision 4): triggers refuse a
// change or removal of an event, an event that does not continue the chain,
// and any change of the head but a move to a higher sequence whose event
// exists. meta keeps the hub ID and the ledger schema fixed and the last
// sequence an open verified.
const sqliteTables = `
CREATE TABLE IF NOT EXISTS meta (
	id       INTEGER PRIMARY KEY CHECK (id = 1),
	hub      TEXT    NOT NULL,
	schema   INTEGER NOT NULL,
	verified INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS events (
	seq        INTEGER PRIMARY KEY,
	hash       TEXT    NOT NULL UNIQUE,
	prev       TEXT    NOT NULL UNIQUE,
	at         TEXT    NOT NULL,
	actor      TEXT    NOT NULL,
	actor_kind TEXT    NOT NULL,
	session    TEXT    NOT NULL,
	host       TEXT    NOT NULL,
	op         TEXT    NOT NULL,
	item       TEXT    NOT NULL,
	station    TEXT    NOT NULL,
	epoch      INTEGER NOT NULL,
	canonical  BLOB    NOT NULL
);
CREATE TABLE IF NOT EXISTS head (
	id    INTEGER PRIMARY KEY CHECK (id = 1),
	seq   INTEGER NOT NULL,
	hash  TEXT    NOT NULL,
	state BLOB    NOT NULL
);
CREATE TRIGGER IF NOT EXISTS events_append BEFORE INSERT ON events
WHEN NEW.seq != (SELECT COALESCE(MAX(seq), 0) FROM events) + 1
  OR NEW.prev != COALESCE((SELECT hash FROM events WHERE seq = NEW.seq - 1), '')
BEGIN SELECT RAISE(ABORT, 'ledger: an event must continue the chain at the last event'); END;
CREATE TRIGGER IF NOT EXISTS events_no_update BEFORE UPDATE ON events
BEGIN SELECT RAISE(ABORT, 'ledger: events are append-only; an event is never changed'); END;
CREATE TRIGGER IF NOT EXISTS events_no_delete BEFORE DELETE ON events
BEGIN SELECT RAISE(ABORT, 'ledger: events are append-only; an event is never deleted'); END;
CREATE TRIGGER IF NOT EXISTS head_insert BEFORE INSERT ON head
WHEN NOT EXISTS (SELECT 1 FROM events WHERE seq = NEW.seq AND hash = NEW.hash)
BEGIN SELECT RAISE(ABORT, 'ledger: the head names an event that does not exist'); END;
CREATE TRIGGER IF NOT EXISTS head_move BEFORE UPDATE ON head
WHEN NEW.id != OLD.id OR NEW.seq <= OLD.seq
  OR NOT EXISTS (SELECT 1 FROM events WHERE seq = NEW.seq AND hash = NEW.hash)
BEGIN SELECT RAISE(ABORT, 'ledger: the head only moves to a higher sequence whose event exists'); END;
CREATE TRIGGER IF NOT EXISTS head_no_delete BEFORE DELETE ON head
BEGIN SELECT RAISE(ABORT, 'ledger: the head is never deleted'); END;
CREATE TRIGGER IF NOT EXISTS meta_fixed BEFORE UPDATE ON meta
WHEN NEW.id != OLD.id OR NEW.hub != OLD.hub OR NEW.schema != OLD.schema
BEGIN SELECT RAISE(ABORT, 'ledger: the hub ID and schema are fixed'); END;
CREATE TRIGGER IF NOT EXISTS meta_no_delete BEFORE DELETE ON meta
BEGIN SELECT RAISE(ABORT, 'ledger: meta is never deleted'); END;
`

// SQLiteStore keeps a factory's ledger in Dir/ledger.db (AC1): WAL mode,
// synchronous FULL and a busy timeout. A commit is a compare-and-append in
// one transaction: BEGIN IMMEDIATE, the head row checked against the
// expected head, the new events inserted, and the head row moved by an
// UPDATE that names the expected sequence and hash and must touch one row.
type SQLiteStore struct {
	Dir string
	db  *sql.DB
}

// errNoSQLiteLedger is LoadHead on a database holding no head yet.
var errNoSQLiteLedger = errors.New("ledger.db: no ledger yet")

// sqliteDSN opens path with the pragmas every connection runs. The busy
// timeout lets BEGIN IMMEDIATE wait for another process's commit.
func sqliteDSN(path string, wal bool) string {
	q := "?_pragma=busy_timeout(10000)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)"
	if wal {
		q += "&_pragma=journal_mode(WAL)"
	}
	return path + q
}

// OpenSQLite opens the SQLite ledger in dir, creating the database and its
// tables when missing. A database holding a ledger is verified first (AC5):
// the chain from meta's last verified sequence to the head and the head
// row's seal and binding; a ledger that fails is refused, naming the first
// bad sequence. A state.json beside it must be a prefix of it (AC7).
func OpenSQLite(dir string) (*SQLiteStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	// The flock serialises transactions and the import; create its file.
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	lock.Close()
	db, err := sql.Open("sqlite", sqliteDSN(filepath.Join(dir, LedgerDB), true))
	if err != nil {
		return nil, err
	}
	s := &SQLiteStore{Dir: dir, db: db}
	if err := s.init(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.verifyOpen(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.checkStaleFile(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) path() string { return filepath.Join(s.Dir, LedgerDB) }

// init creates the tables of a new database in one transaction.
func (s *SQLiteStore) init() error {
	var layout int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&layout); err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	switch layout {
	case sqliteLayout:
		return nil
	case 0:
	default:
		return fmt.Errorf("ledger.db: table layout %d, this satelle knows %d; update satelle", layout, sqliteLayout)
	}
	return s.immediate(func(c *sql.Conn) error { return createTables(c) })
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func createTables(c execer) error {
	if _, err := c.ExecContext(context.Background(), sqliteTables); err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	_, err := c.ExecContext(context.Background(), fmt.Sprintf("PRAGMA user_version = %d", sqliteLayout))
	return err
}

// immediate runs fn in a BEGIN IMMEDIATE transaction on one connection: the
// write lock is taken first, so the head it reads is the head it commits on.
func (s *SQLiteStore) immediate(fn func(*sql.Conn) error) (err error) {
	ctx := context.Background()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	defer func() {
		if err != nil {
			_, _ = c.ExecContext(ctx, "ROLLBACK")
		}
	}()
	if err := fn(c); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	return nil
}

// read runs fn in one read transaction, a consistent snapshot in WAL mode.
func (s *SQLiteStore) read(fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(tx)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// headRow reads the head row; ok is false on a database with no ledger.
func headRow(q querier) (head Head, state []byte, ok bool, err error) {
	err = q.QueryRowContext(context.Background(), "SELECT seq, hash, state FROM head WHERE id = 1").Scan(&head.Seq, &head.Hash, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return Head{}, nil, false, nil
	}
	if err != nil {
		return Head{}, nil, false, fmt.Errorf("ledger.db: %w", err)
	}
	return head, state, true, nil
}

// decodeState decodes a head row's sealed state as strictly as state.json.
func decodeState(b []byte, head Head) (*State, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var st State
	if err := dec.Decode(&st); err != nil {
		return nil, fmt.Errorf("ledger.db: head row: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("ledger.db: head row: trailing data")
	}
	if len(st.Events) != 0 || st.Sequence != head.Seq {
		return nil, fmt.Errorf("ledger.db: the head row's state at sequence %d is not bound to head %d", st.Sequence, head.Seq)
	}
	return &st, nil
}

// events reads the events after sequence after up to and including to.
func events(q querier, after, to uint64) ([]Event, error) {
	if to <= after {
		return nil, nil
	}
	rows, err := q.QueryContext(context.Background(),
		`SELECT seq, hash, prev, at, actor, actor_kind, session, host, op, item, station, epoch, canonical
		 FROM events WHERE seq > ? AND seq <= ? ORDER BY seq`, after, to)
	if err != nil {
		return nil, fmt.Errorf("ledger.db: %w", err)
	}
	defer rows.Close()
	out := make([]Event, 0, to-after)
	for rows.Next() {
		var col Event
		var canonical []byte
		if err := rows.Scan(&col.Sequence, &col.Hash, &col.Prev, &col.At, &col.Actor, &col.ActorKind, &col.Session,
			&col.Host, &col.Operation, &col.Subject, &col.Station, &col.Epoch, &canonical); err != nil {
			return nil, fmt.Errorf("ledger.db: %w", err)
		}
		e, err := decodeEvent(col, canonical)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ledger.db: %w", err)
	}
	if uint64(len(out)) != to-after {
		return nil, fmt.Errorf("ledger.db: events %d to %d are incomplete: %d rows", after+1, to, len(out))
	}
	return out, nil
}

// decodeEvent takes an event from its canonical bytes, the record its hash
// covers; the columns beside them are an index and must agree with them.
func decodeEvent(col Event, canonical []byte) (Event, error) {
	dec := json.NewDecoder(bytes.NewReader(canonical))
	dec.DisallowUnknownFields()
	var env ledger.Envelope
	if err := dec.Decode(&env); err != nil {
		return Event{}, fmt.Errorf("ledger.db: event %d: %w", col.Sequence, err)
	}
	e := env.Event(col.Hash)
	// The hash covers the canonical form: bytes that decode to the same
	// event in another encoding, or with anything after it, were rewritten.
	if !bytes.Equal(canonical, e.Canonical()) {
		return Event{}, fmt.Errorf("ledger: event %d: its stored bytes are not its canonical form: changed outside Satelle (tampering)", col.Sequence)
	}
	if col.Evidence = e.Evidence; e != col {
		return Event{}, fmt.Errorf("ledger: event %d: its columns do not match its canonical bytes: changed outside Satelle", col.Sequence)
	}
	return e, nil
}

// LoadHead returns the head and the sealed state in the head row.
func (s *SQLiteStore) LoadHead() (Head, *State, error) {
	var head Head
	var st *State
	err := s.read(func(tx *sql.Tx) error {
		h, b, ok, err := headRow(tx)
		if err != nil {
			return err
		}
		if !ok {
			return errNoSQLiteLedger
		}
		head = h
		st, err = decodeState(b, h)
		return err
	})
	if err != nil {
		return Head{}, nil, err
	}
	return head, st, nil
}

// ReadEvents returns the events after sequence after, at most limit.
func (s *SQLiteStore) ReadEvents(after uint64, limit int) ([]Event, error) {
	var out []Event
	err := s.read(func(tx *sql.Tx) error {
		head, _, ok, err := headRow(tx)
		if err != nil {
			return err
		}
		if !ok {
			return errNoSQLiteLedger
		}
		if after > head.Seq {
			return fmt.Errorf("ledger: no events after %d: the head is at %d", after, head.Seq)
		}
		to := head.Seq
		if limit > 0 && after+uint64(limit) < to {
			to = after + uint64(limit)
		}
		out, err = events(tx, after, to)
		return err
	})
	return out, err
}

// loadFull reads the head row and the chain to it in one read transaction.
func (s *SQLiteStore) loadFull() (*State, Head, error) {
	var st *State
	var head Head
	err := s.read(func(tx *sql.Tx) error {
		h, b, ok, err := headRow(tx)
		if err != nil {
			return err
		}
		if !ok {
			return errNoSQLiteLedger
		}
		if st, err = decodeState(b, h); err != nil {
			return err
		}
		head = h
		st.Events, err = events(tx, 0, h.Seq)
		return err
	})
	if err != nil {
		return nil, Head{}, err
	}
	if err := verifyLoaded(st, head); err != nil {
		return nil, Head{}, err
	}
	return st, head, nil
}

// Commit appends events after expected and moves the head row to the last
// of them with state, in one transaction, only where the head row still
// holds expected (AC3); otherwise it writes nothing and returns ErrStaleHead.
func (s *SQLiteStore) Commit(expected Head, evs []Event, state *State) error {
	if err := CheckCommit(expected, evs, state); err != nil {
		return err
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	next := HeadOf(evs)
	ctx := context.Background()
	return s.immediate(func(c *sql.Conn) error {
		current, _, exists, err := headRow(c)
		if err != nil {
			return err
		}
		create := expected == Head{}
		switch {
		case create && exists:
			return fmt.Errorf("factory %s already exists: %w", s.Dir, ErrStaleHead)
		case !create && current != expected:
			return ErrStaleHead
		}
		if err := insertEvents(c, evs); err != nil {
			return err
		}
		if create {
			if _, err := c.ExecContext(ctx, "INSERT INTO meta (id, hub, schema, verified) VALUES (1, ?, ?, ?)",
				state.HubID, state.Schema, next.Seq); err != nil {
				return fmt.Errorf("ledger.db: %w", err)
			}
			_, err := c.ExecContext(ctx, "INSERT INTO head (id, seq, hash, state) VALUES (1, ?, ?, ?)", next.Seq, next.Hash, b)
			if err != nil {
				return fmt.Errorf("ledger.db: %w", err)
			}
			return nil
		}
		res, err := c.ExecContext(ctx, "UPDATE head SET seq = ?, hash = ?, state = ? WHERE id = 1 AND seq = ? AND hash = ?",
			next.Seq, next.Hash, b, expected.Seq, expected.Hash)
		if err != nil {
			return fmt.Errorf("ledger.db: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrStaleHead
		}
		// The chain to expected was verified and the new events chain onto
		// it (CheckCommit), so a verified head moves with the commit.
		_, err = c.ExecContext(ctx, "UPDATE meta SET verified = ? WHERE id = 1 AND verified = ?", next.Seq, expected.Seq)
		return err
	})
}

func insertEvents(c execer, evs []Event) error {
	ctx := context.Background()
	for _, e := range evs {
		if _, err := c.ExecContext(ctx,
			`INSERT INTO events (seq, hash, prev, at, actor, actor_kind, session, host, op, item, station, epoch, canonical)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.Sequence, e.Hash, e.Prev, e.At, e.Actor, e.ActorKind, e.Session, e.Host, e.Operation, e.Subject,
			e.Station, e.Epoch, e.Canonical()); err != nil {
			return fmt.Errorf("ledger.db: event %d: %w", e.Sequence, err)
		}
	}
	return nil
}

// exclusive holds the runtime's flock for a whole transaction, as the file
// store does, and refuses a retired writer or a joined replica first. The
// head compare in Commit is the guarantee; the lock stops two processes on
// one host spending retries on one ledger.
func (s *SQLiteStore) exclusive(fn func(LedgerStore) error) error {
	return lockDir(s.Dir, false, func() error {
		if err := writable(s.Dir); err != nil {
			return err
		}
		return fn(s)
	})
}

// verifyOpen is the check an open makes (AC5): the events from meta's last
// verified sequence to the head continue the chain, the head row names the
// last of them, and its state holds the integrity digest bound to it. A
// ledger that passes is recorded as verified to its head.
func (s *SQLiteStore) verifyOpen() error {
	var head Head
	err := s.read(func(tx *sql.Tx) error {
		h, b, ok, err := headRow(tx)
		if err != nil || !ok {
			return err
		}
		head = h
		var hub string
		var schema int
		var verified uint64
		if err := tx.QueryRow("SELECT hub, schema, verified FROM meta WHERE id = 1").Scan(&hub, &schema, &verified); err != nil {
			return fmt.Errorf("ledger.db: meta: %w", err)
		}
		if verified > h.Seq {
			return fmt.Errorf("ledger.db: verified to %d beyond the head %d: changed outside Satelle", verified, h.Seq)
		}
		anchor := Head{}
		if verified > 0 {
			anchor.Seq = verified
			if err := tx.QueryRow("SELECT hash FROM events WHERE seq = ?", verified).Scan(&anchor.Hash); err != nil {
				return fmt.Errorf("ledger.db: event %d: %w", verified, err)
			}
		}
		newer, err := events(tx, verified, h.Seq)
		if err != nil {
			return err
		}
		if err := verifyOnto(anchor, newer); err != nil {
			return fmt.Errorf("%w; the store refuses writes until a person restores ledger.db", err)
		}
		var last uint64
		if err := tx.QueryRow("SELECT COALESCE(MAX(seq), 0) FROM events").Scan(&last); err != nil {
			return fmt.Errorf("ledger.db: %w", err)
		}
		if tip := HeadOf(newer); last != h.Seq || len(newer) > 0 && tip != h || len(newer) == 0 && anchor != h {
			return fmt.Errorf("ledger.db: the head row names %d %s, not the last event %d: changed outside Satelle (tampering)", h.Seq, h.Hash, last)
		}
		st, err := decodeState(b, h)
		if err != nil {
			return err
		}
		if st.HubID != hub || st.Schema != schema {
			return fmt.Errorf("ledger.db: the head row's hub %s schema %d differ from meta's %s %d: changed outside Satelle (tampering)", st.HubID, st.Schema, hub, schema)
		}
		if st.Integrity == "" || st.Integrity != integrityAt(st, h.Hash) {
			return fmt.Errorf("ledger.db: items, authority or policy do not match the integrity digest bound to event %d: the head row was changed outside Satelle (tampering); the store refuses it", h.Seq)
		}
		return nil
	})
	if err != nil || head.Seq == 0 {
		return err
	}
	// Recording progress is an optimisation for the next open: a read-only
	// or busy database still serves a verified ledger.
	_, _ = s.db.Exec("UPDATE meta SET verified = ? WHERE id = 1 AND verified < ?", head.Seq, head.Seq)
	return nil
}

// checkStaleFile refuses a runtime holding both ledgers (AC7) unless the
// chain in state.json is a prefix of ledger.db's: the same hub ID and the
// same hash at state.json's head sequence. Then ledger.db is the ledger
// and state.json is reported stale.
func (s *SQLiteStore) checkStaleFile() error {
	if _, err := os.Lstat(filepath.Join(s.Dir, "state.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	file, err := ReadStateFile(s.Dir)
	if err != nil {
		return fmt.Errorf("%s holds ledger.db and an unreadable state.json (%v); move state.json aside", s.Dir, err)
	}
	fileHead := HeadOf(file.Events)
	var hub, at string
	var head Head
	err = s.read(func(tx *sql.Tx) error {
		h, _, ok, err := headRow(tx)
		if err != nil || !ok {
			return err
		}
		head = h
		if err := tx.QueryRow("SELECT hub FROM meta WHERE id = 1").Scan(&hub); err != nil {
			return err
		}
		err = tx.QueryRow("SELECT hash FROM events WHERE seq = ?", fileHead.Seq).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("ledger.db: %w", err)
	}
	if hub == "" || hub != file.HubID || fileHead.Seq == 0 || fileHead.Hash == "" || at == "" || at != fileHead.Hash {
		return fmt.Errorf("%s holds two ledgers: state.json (hub %s, head %d %s) and ledger.db (hub %s, head %d %s), and state.json's chain is not a prefix of ledger.db's; Satelle refuses to start until a person keeps one and moves the other aside",
			s.Dir, file.HubID, fileHead.Seq, fileHead.Hash, hub, head.Seq, head.Hash)
	}
	fmt.Fprintf(LedgerNotices, "satelle: %s: state.json (head %d) is stale: its chain is a prefix of ledger.db's (head %d); using ledger.db\n",
		s.Dir, fileHead.Seq, head.Seq)
	return nil
}

// headMark returns the head row's sequence and hash without the state.
func (s *SQLiteStore) headMark() (Head, error) {
	var head Head
	err := s.db.QueryRow("SELECT seq, hash FROM head WHERE id = 1").Scan(&head.Seq, &head.Hash)
	if errors.Is(err, sql.ErrNoRows) {
		return Head{}, errNoSQLiteLedger
	}
	return head, err
}

// LedgerNotices receives the one-line notices of the SQLite store: an
// import of state.json and a stale state.json beside ledger.db.
var LedgerNotices io.Writer = os.Stderr

// SQLiteRuntimes makes this process keep a factory runtime's ledger in
// SQLite: init creates ledger.db, and Open imports a runtime's state.json
// into it once (AC6). A runtime is a ledger directory with satelle.toml
// beside it (.satelle/runtime). satelle sets it; satelle-dev leaves it off,
// so a hosted volume keeps /data/authority/state.json (SPEC 22.4 decision 6).
var SQLiteRuntimes bool

// isRuntime reports whether dir is a factory runtime: satelle.toml beside it.
func isRuntime(dir string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(filepath.Clean(dir)), "satelle.toml"))
	return err == nil
}

// useSQLite reports whether a new ledger in dir is created in SQLite.
func useSQLite(dir string) bool { return SQLiteRuntimes && isRuntime(dir) }

var shared struct {
	sync.Mutex
	stores map[string]*SQLiteStore
}

// sharedSQLite is this process's one handle on dir's ledger.db, opened and
// verified once.
func sharedSQLite(dir string) (*SQLiteStore, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	shared.Lock()
	defer shared.Unlock()
	if s := shared.stores[abs]; s != nil {
		return s, nil
	}
	s, err := OpenSQLite(abs)
	if err != nil {
		return nil, err
	}
	if shared.stores == nil {
		shared.stores = map[string]*SQLiteStore{}
	}
	shared.stores[abs] = s
	return s, nil
}

// hasSQLite reports whether dir holds a SQLite ledger.
func hasSQLite(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, LedgerDB))
	return err == nil
}

// failedStore is a store that could not be opened: every operation answers
// with why, so a damaged ledger refuses reads and writes.
type failedStore struct{ err error }

func (f failedStore) LoadHead() (Head, *State, error)         { return Head{}, nil, f.err }
func (f failedStore) ReadEvents(uint64, int) ([]Event, error) { return nil, f.err }
func (f failedStore) Commit(Head, []Event, *State) error      { return f.err }
func (f failedStore) exclusive(func(LedgerStore) error) error { return f.err }
func (f failedStore) loadFull() (*State, Head, error)         { return nil, Head{}, f.err }

// writable refuses a transaction on a retired writer or beside a joined
// replica, whichever store holds the ledger.
func writable(dir string) error {
	f := &Factory{Dir: dir}
	if target, err := f.RetiredTo(); err != nil {
		return err
	} else if target != "" {
		return fmt.Errorf("local writer retired to %s; join the hub", target)
	}
	// Joining never converts an old local ledger into another authority.
	// Legacy callers must not write a shadow history beside a replica.
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("joined replica: submit the command to the hub")
	}
	return nil
}

// importFileLedger moves a runtime's state.json into ledger.db once (AC6),
// under the store lock: every event and the sealed state in one
// transaction, into a database beside the runtime that only becomes
// ledger.db once committed, after checking that the imported head equals
// the file's. state.json is then renamed state.json.migrated. A crash
// before the rename leaves no ledger.db, and the next open starts over.
func importFileLedger(dir string) error {
	if hasSQLite(dir) {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(dir, "state.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return lockDir(dir, true, func() error {
		if hasSQLite(dir) {
			return nil // another process imported it while this one waited
		}
		st, head, err := NewFileStore(dir).loadFull()
		if err != nil {
			return err
		}
		if st.upgraded {
			return nil // a schema 2 ledger is upgraded by its next write first
		}
		chain := st.Events
		sealed := sealedState(st)
		if err := CheckCommit(Head{}, chain, sealed); err != nil {
			return fmt.Errorf("import state.json: %w", err)
		}
		b, err := json.Marshal(sealed)
		if err != nil {
			return err
		}
		tmp := filepath.Join(dir, LedgerDB+".import")
		for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
			if err := os.Remove(tmp + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		// A rollback journal, not WAL, so that the committed import is one
		// file to rename; ledger.db switches to WAL when it is opened.
		db, err := sql.Open("sqlite", sqliteDSN(tmp, false))
		if err != nil {
			return err
		}
		imp := &SQLiteStore{Dir: dir, db: db}
		err = imp.immediate(func(c *sql.Conn) error {
			if err := createTables(c); err != nil {
				return err
			}
			if err := insertEvents(c, chain); err != nil {
				return err
			}
			ctx := context.Background()
			if _, err := c.ExecContext(ctx, "INSERT INTO head (id, seq, hash, state) VALUES (1, ?, ?, ?)", head.Seq, head.Hash, b); err != nil {
				return fmt.Errorf("ledger.db: %w", err)
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO meta (id, hub, schema, verified) VALUES (1, ?, ?, ?)", st.HubID, st.Schema, head.Seq); err != nil {
				return fmt.Errorf("ledger.db: %w", err)
			}
			got, _, ok, err := headRow(c)
			if err != nil {
				return err
			}
			if !ok || got != head {
				return fmt.Errorf("import state.json: the imported head %d %s is not the file's %d %s", got.Seq, got.Hash, head.Seq, head.Hash)
			}
			return importHook(c)
		})
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if err := syncFile(tmp); err != nil {
			return err
		}
		if err := hostfs.Replace(tmp, filepath.Join(dir, LedgerDB)); err != nil {
			return err
		}
		if err := hostfs.SyncDir(dir); err != nil {
			return err
		}
		if err := hostfs.Replace(filepath.Join(dir, "state.json"), filepath.Join(dir, "state.json.migrated")); err != nil {
			return err
		}
		if err := hostfs.SyncDir(dir); err != nil {
			return err
		}
		fmt.Fprintf(LedgerNotices, "satelle: moved the ledger at head %d %s from state.json to ledger.db (state.json kept as state.json.migrated)\n", head.Seq, head.Hash)
		return nil
	})
}

// importHook runs inside the import transaction before it commits; tests
// replace it to stand for a crash there.
var importHook = func(*sql.Conn) error { return nil }

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// HasLedger reports whether dir holds a local ledger: ledger.db or
// state.json.
func HasLedger(dir string) (bool, error) {
	for _, name := range []string{LedgerDB, "state.json"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// readSQLite reads the whole State in dir/ledger.db on its own connection,
// without verifying it (ReadSnapshot).
func readSQLite(dir string) (*State, error) {
	db, err := sql.Open("sqlite", sqliteDSN(filepath.Join(dir, LedgerDB), false))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var st *State
	err = (&SQLiteStore{Dir: dir, db: db}).read(func(tx *sql.Tx) error {
		h, b, ok, err := headRow(tx)
		if err != nil {
			return err
		}
		if !ok {
			return errNoSQLiteLedger
		}
		if st, err = decodeState(b, h); err != nil {
			return err
		}
		st.Events, err = events(tx, 0, h.Seq)
		return err
	})
	if err != nil {
		return nil, err
	}
	st.obsDir = filepath.Join(dir, "observations")
	return st, nil
}

// LedgerInfo describes where a factory keeps its ledger (satelle doctor).
type LedgerInfo struct {
	Kind     string // "sqlite" or "file"
	Path     string
	Size     int64 // bytes on disk, the WAL included
	Head     Head
	Verified uint64 // the last sequence verified on open (the file store verifies all on load)
}

// Describe reports the factory's ledger store (AC8): its kind, path, size,
// head and last verified sequence.
func (f *Factory) Describe() (LedgerInfo, error) {
	switch store := f.ledger().(type) {
	case *SQLiteStore:
		info := LedgerInfo{Kind: "sqlite", Path: store.path()}
		for _, suffix := range []string{"", "-wal"} {
			if fi, err := os.Stat(store.path() + suffix); err == nil {
				info.Size += fi.Size()
			}
		}
		var err error
		if info.Head, err = store.headMark(); err != nil {
			return info, err
		}
		err = store.db.QueryRow("SELECT verified FROM meta WHERE id = 1").Scan(&info.Verified)
		return info, err
	case *FileStore:
		info := LedgerInfo{Kind: "file", Path: store.path()}
		fi, err := os.Stat(store.path())
		if err != nil {
			return info, err
		}
		info.Size = fi.Size()
		_, head, err := store.loadFull()
		info.Head, info.Verified = head, head.Seq
		return info, err
	case failedStore:
		return LedgerInfo{}, store.err
	default:
		head, _, err := store.LoadHead()
		return LedgerInfo{Kind: fmt.Sprintf("%T", store), Head: head}, err
	}
}

// StateFile is the ledger as state.json holds it, s being the verified
// State at the head the caller loaded: the file itself for the file store,
// else rendered from s, the chain and the sealed state in one document, as
// the seed archive carries it (AC8).
func (f *Factory) StateFile(s *State) ([]byte, error) {
	if fs, ok := f.ledger().(*FileStore); ok {
		if info, err := os.Lstat(fs.path()); err != nil {
			return nil, err
		} else if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", fs.path())
		}
		return os.ReadFile(fs.path())
	}
	if uint64(len(s.Events)) != s.Sequence || s.Integrity == "" {
		return nil, errors.New("state.json is rendered from a verified state with its whole chain")
	}
	return json.Marshal(s)
}

// Mark is a cheap token that changes when the ledger's head moves: the head
// row's sequence and hash, or the file's identity for state.json. A long
// poll compares marks instead of loading the ledger.
func (f *Factory) Mark() (string, error) {
	switch store := f.ledger().(type) {
	case *SQLiteStore:
		head, err := store.headMark()
		return fmt.Sprintf("%d %s", head.Seq, head.Hash), err
	case *FileStore:
		fi, err := os.Stat(store.path())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d", fi.ModTime().UnixNano(), fi.Size()), nil
	default:
		head, _, err := store.LoadHead()
		return fmt.Sprintf("%d %s", head.Seq, head.Hash), err
	}
}

// StatePath is the path of state.json when the factory keeps its ledger in
// the file store, else "".
func (f *Factory) StatePath() string {
	if fs, ok := f.ledger().(*FileStore); ok {
		return fs.path()
	}
	return ""
}
