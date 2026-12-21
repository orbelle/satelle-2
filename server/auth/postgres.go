package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres keeps the sign-in records in one Postgres database (SPEC 17.3),
// so more than one machine can serve them. The schema is versioned: every
// start applies the migrations it lacks in one transaction, under an
// advisory lock, so machines starting together apply each once.

// Advisory lock keys of the sign-in records: schema migrations, the device
// requests and the one import of a volume's auth files.
const (
	lockMigrate int64 = 0x5a7e11e0a0000001
	lockDevices int64 = 0x5a7e11e0a0000002
	lockImport  int64 = 0x5a7e11e0a0000003
	lockClients int64 = 0x5a7e11e0a0000004
	lockAttempt int32 = 0x5a7e11e5
)

// MigrationLock is the advisory lock every schema migration of satelle-server's
// database runs under (the sign-in records here, the ledger in
// server/ledgerpg), so machines starting together apply each once.
const MigrationLock = lockMigrate

// opTimeout bounds one store operation against the database.
const opTimeout = 15 * time.Second

// migrations are the schema's versions, in order: version i+1 is
// migrations[i]. Never edit one that has shipped; append another.
var migrations = []string{
	// 1: accounts, bindings, grants (sessions and tokens), authorization
	// codes, device requests and wrong-code counts, invitations (none are
	// written yet) and the record of an import of a volume's auth files.
	`CREATE TABLE auth_accounts (
		key            text PRIMARY KEY,
		namespace      text NOT NULL,
		subject        text NOT NULL,
		email          text NOT NULL DEFAULT '',
		email_verified boolean NOT NULL DEFAULT false,
		created        timestamptz NOT NULL,
		last_sign_in   timestamptz NOT NULL,
		UNIQUE (namespace, subject)
	);
	CREATE TABLE auth_bindings (
		account   text PRIMARY KEY,
		principal text NOT NULL UNIQUE,
		owner     boolean NOT NULL DEFAULT false,
		created   timestamptz NOT NULL
	);
	CREATE UNIQUE INDEX auth_bindings_one_owner ON auth_bindings (owner) WHERE owner;
	CREATE TABLE auth_grants (
		digest    text PRIMARY KEY,
		bucket    text NOT NULL CHECK (bucket IN ('tokens', 'sessions')),
		account   text NOT NULL,
		kind      text NOT NULL,
		principal text NOT NULL DEFAULT '',
		host      text NOT NULL DEFAULT '',
		created   timestamptz NOT NULL,
		expires   timestamptz NOT NULL
	);
	CREATE INDEX auth_grants_bucket_created ON auth_grants (bucket, created);
	CREATE TABLE auth_codes (
		digest         text PRIMARY KEY,
		account        text NOT NULL,
		client_id      text NOT NULL,
		redirect_uri   text NOT NULL,
		resource       text NOT NULL,
		code_challenge text NOT NULL,
		created        timestamptz NOT NULL,
		expires        timestamptz NOT NULL
	);
	CREATE TABLE auth_device_requests (
		digest           text PRIMARY KEY,
		user_code_digest text NOT NULL,
		user_code        text NOT NULL,
		principal        text NOT NULL DEFAULT '',
		host             text NOT NULL,
		expires          timestamptz NOT NULL,
		interval_ns      bigint NOT NULL,
		last_poll        timestamptz,
		state            smallint NOT NULL DEFAULT 0,
		account          text NOT NULL DEFAULT '',
		granted          text NOT NULL DEFAULT ''
	);
	CREATE INDEX auth_device_requests_user_code ON auth_device_requests (user_code_digest);
	CREATE TABLE auth_device_failures (
		key    text PRIMARY KEY,
		count  integer NOT NULL,
		first  timestamptz NOT NULL,
		locked timestamptz
	);
	CREATE TABLE auth_invitations (
		digest     text PRIMARY KEY,
		principal  text NOT NULL,
		email      text NOT NULL DEFAULT '',
		invited_by text NOT NULL,
		created    timestamptz NOT NULL,
		expires    timestamptz NOT NULL,
		accepted   timestamptz,
		account    text NOT NULL DEFAULT ''
	);
	CREATE TABLE auth_imports (
		id       smallint PRIMARY KEY CHECK (id = 1),
		imported timestamptz NOT NULL,
		accounts integer NOT NULL,
		bindings integer NOT NULL,
		tokens   integer NOT NULL,
		sessions integer NOT NULL,
		codes    integer NOT NULL
	);`,
	// 2: lease credentials (SPEC 17.3): the item and epoch a lease grant is
	// bound to, the driver principal that dispatched it and the device
	// grant it was minted from.
	`ALTER TABLE auth_grants
		ADD COLUMN item       text   NOT NULL DEFAULT '',
		ADD COLUMN epoch      bigint NOT NULL DEFAULT 0,
		ADD COLUMN dispatcher text   NOT NULL DEFAULT '',
		ADD COLUMN parent     text   NOT NULL DEFAULT '';`,
	// 3: sign-in grants (story 02): a grant's record, the grant each access
	// token names, and rotating refresh tokens kept until they lapse so a
	// rotated one presented again is detected.
	`ALTER TABLE auth_grants ADD COLUMN grant_id text NOT NULL DEFAULT '';
	CREATE INDEX auth_grants_grant_id ON auth_grants (grant_id) WHERE grant_id <> '';
	CREATE TABLE auth_signin_grants (
		id        text PRIMARY KEY,
		account   text NOT NULL,
		principal text NOT NULL DEFAULT '',
		kind      text NOT NULL,
		host      text NOT NULL DEFAULT '',
		created   timestamptz NOT NULL,
		last_used timestamptz NOT NULL,
		expires   timestamptz
	);
	CREATE TABLE auth_refresh (
		digest   text PRIMARY KEY,
		grant_id text NOT NULL,
		created  timestamptz NOT NULL,
		expires  timestamptz NOT NULL,
		rotated  timestamptz
	);
	CREATE INDEX auth_refresh_grant_id ON auth_refresh (grant_id);`,
	`ALTER TABLE auth_signin_grants
		ADD COLUMN client_id   text   NOT NULL DEFAULT '',
		ADD COLUMN client_name text   NOT NULL DEFAULT '',
		ADD COLUMN factories   text[] NOT NULL DEFAULT '{}',
		ADD COLUMN scope       text   NOT NULL DEFAULT '';
	ALTER TABLE auth_codes
		ADD COLUMN client_name text   NOT NULL DEFAULT '',
		ADD COLUMN factories   text[] NOT NULL DEFAULT '{}',
		ADD COLUMN scope       text   NOT NULL DEFAULT '';
	CREATE TABLE auth_mcp_clients (
		id            text PRIMARY KEY,
		name          text NOT NULL DEFAULT '',
		redirect_uris text[] NOT NULL,
		grant_types   text[] NOT NULL,
		source        text NOT NULL DEFAULT '',
		created       timestamptz NOT NULL,
		last_used     timestamptz NOT NULL
	);
	CREATE INDEX auth_mcp_clients_last_used ON auth_mcp_clients (last_used);
	CREATE TABLE auth_revoked_grants (
		id          text PRIMARY KEY,
		account     text NOT NULL,
		client_id   text NOT NULL,
		client_name text NOT NULL DEFAULT '',
		factories   text[] NOT NULL DEFAULT '{}',
		scope       text NOT NULL DEFAULT '',
		created     timestamptz NOT NULL,
		revoked     timestamptz NOT NULL
	);`,
	`ALTER TABLE auth_signin_grants
		ADD COLUMN signed_in timestamptz,
		ADD COLUMN approved  timestamptz;
	ALTER TABLE auth_device_requests
		ADD COLUMN signed_in timestamptz,
		ADD COLUMN approved  timestamptz;`,
	`CREATE TABLE auth_notes (
		kind    text NOT NULL,
		key     text NOT NULL,
		body    bytea NOT NULL,
		expires timestamptz,
		PRIMARY KEY (kind, key)
	);
	CREATE INDEX auth_notes_expires ON auth_notes (kind, expires) WHERE expires IS NOT NULL;
	CREATE TABLE auth_attempts (
		kind   text NOT NULL,
		source text NOT NULL,
		at     timestamptz NOT NULL
	);
	CREATE INDEX auth_attempts_at ON auth_attempts (kind, source, at);`,
	// 8: every binding, token, grant, device request and invitation is one
	// factory's (the owner's ruling of 2026-12-20: the token is the
	// authentication, nothing crosses factories by name). A row naming no
	// factory ('') is the factory pinned in auth_legacy_factory: the default
	// when the server first adopted them.
	`ALTER TABLE auth_bindings ADD COLUMN factory text NOT NULL DEFAULT '';
	ALTER TABLE auth_bindings DROP CONSTRAINT auth_bindings_pkey;
	ALTER TABLE auth_bindings DROP CONSTRAINT auth_bindings_principal_key;
	ALTER TABLE auth_bindings ADD PRIMARY KEY (factory, account);
	ALTER TABLE auth_bindings ADD CONSTRAINT auth_bindings_factory_principal_key UNIQUE (factory, principal);
	DROP INDEX auth_bindings_one_owner;
	CREATE UNIQUE INDEX auth_bindings_one_owner ON auth_bindings (factory) WHERE owner;
	CREATE INDEX auth_bindings_account ON auth_bindings (account);
	ALTER TABLE auth_grants ADD COLUMN factory text NOT NULL DEFAULT '';
	ALTER TABLE auth_signin_grants ADD COLUMN factory text NOT NULL DEFAULT '';
	ALTER TABLE auth_device_requests ADD COLUMN factory text NOT NULL DEFAULT '';
	ALTER TABLE auth_invitations ADD COLUMN factory text NOT NULL DEFAULT '';`,
	// 9: the factory whose rows name none ('') is pinned: the default when
	// the server first adopted them, so a later change of the default does
	// not move them. IF NOT EXISTS: a database that ran schema 7 as commit
	// 6cbf14f8 had it, created there, and one that ran it before has not.
	`CREATE TABLE IF NOT EXISTS auth_legacy_factory (
		single  boolean PRIMARY KEY DEFAULT true CHECK (single),
		factory text NOT NULL
	);`,
	// sto_3491dfaf: the grants revoked recently, which every app keeps
	// in its in-memory deny list until their signed tokens have expired.
	`CREATE TABLE IF NOT EXISTS auth_denied_grants (
		grant_id text PRIMARY KEY,
		revoked  timestamptz NOT NULL
	);
	CREATE INDEX IF NOT EXISTS auth_denied_grants_revoked ON auth_denied_grants (revoked);`,
	// 11: auth_legacy_factory again, idempotent: a database that ran the
	// signed-token branch before routing's migration 9 was merged recorded
	// 9 as the denied-grants table and never created it; Adopt needs it.
	`CREATE TABLE IF NOT EXISTS auth_legacy_factory (
		single  boolean PRIMARY KEY DEFAULT true CHECK (single),
		factory text NOT NULL
	);`,
}

// SchemaVersion is the schema version this build migrates the database to.
func SchemaVersion() int { return len(migrations) }

type pg struct{ pool *pgxpool.Pool }

// OpenPostgres connects to the database at connURL, applies the schema
// migrations it lacks and returns a store keeping its records there. Its
// errors never carry the URL's password; logf, when set, is told what the
// migration did.
func OpenPostgres(ctx context.Context, connURL string, logf func(format string, args ...any), configure ...func(*pgxpool.Config)) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(connURL)
	if err != nil {
		return nil, errors.New("not a valid Postgres connection URL")
	}
	for _, c := range configure {
		c(cfg)
	}
	fail := func(what string, err error) error {
		return fmt.Errorf("%s: %s", what, redact(err.Error(), connURL))
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fail("cannot connect to Postgres", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fail("cannot connect to Postgres", err)
	}
	from, err := migrate(pingCtx, pool)
	if err != nil {
		pool.Close()
		return nil, fail("cannot migrate the sign-in schema", err)
	}
	if logf != nil {
		if from == len(migrations) {
			logf("sign-in records in Postgres: schema at version %d", from)
		} else {
			logf("sign-in records in Postgres: schema migrated from version %d to %d", from, len(migrations))
		}
	}
	return &Store{b: &pg{pool: pool}}, nil
}

// migrate applies the migrations the database lacks, in one transaction
// under an advisory lock, and returns the version it found.
func migrate(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockMigrate); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS auth_migrations (
		version integer PRIMARY KEY,
		applied timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return 0, err
	}
	var have int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM auth_migrations`).Scan(&have); err != nil {
		return 0, err
	}
	if have > len(migrations) {
		return have, fmt.Errorf("the database's sign-in schema is at version %d, newer than this satelle-server's %d", have, len(migrations))
	}
	for v := have + 1; v <= len(migrations); v++ {
		if _, err := tx.Exec(ctx, migrations[v-1]); err != nil {
			return have, fmt.Errorf("migration %d: %w", v, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO auth_migrations (version) VALUES ($1)`, v); err != nil {
			return have, err
		}
	}
	return have, tx.Commit(ctx)
}

// Redact replaces every password connURL carries, and PGPASSWORD's, in msg,
// so that no error or log line carries it.
func Redact(msg, connURL string) string { return redact(msg, connURL) }

// redact replaces every password connURL carries, and PGPASSWORD's, in msg.
func redact(msg, connURL string) string {
	var secrets []string
	if u, err := url.Parse(connURL); err == nil {
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				secrets = append(secrets, p, url.QueryEscape(p), url.PathEscape(p))
			}
			if _, raw, ok := strings.Cut(u.User.String(), ":"); ok {
				secrets = append(secrets, raw)
			}
		}
		// A password in the query is a secret with or without userinfo.
		for _, p := range u.Query()["password"] {
			secrets = append(secrets, p, url.QueryEscape(p), url.PathEscape(p))
		}
		for _, kv := range strings.Split(u.RawQuery, "&") {
			if k, v, ok := strings.Cut(kv, "="); ok && k == "password" {
				secrets = append(secrets, v)
			}
		}
	}
	for _, m := range keywordPassword.FindAllStringSubmatch(connURL, -1) {
		secrets = append(secrets, strings.Trim(m[1], "'"))
	}
	if p := os.Getenv("PGPASSWORD"); p != "" {
		secrets = append(secrets, p)
	}
	for _, p := range secrets {
		if p != "" {
			msg = strings.ReplaceAll(msg, p, "xxxxx")
		}
	}
	return msg
}

var keywordPassword = regexp.MustCompile(`password\s*=\s*('(?:[^'\\]|\\.)*'|\S+)`)

func (p *pg) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), opTimeout)
}

func (p *pg) close() error {
	p.pool.Close()
	return nil
}

// ts is a time as Postgres keeps it: UTC, to the microsecond.
func ts(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// nullTS is NULL for the zero time.
func nullTS(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return ts(t)
}

func fromNull(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func (p *pg) saveAccount(a Account) (Account, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	a.Created, a.LastSignIn = ts(a.Created), ts(a.LastSignIn)
	err := p.pool.QueryRow(ctx, `INSERT INTO auth_accounts AS a (key, namespace, subject, email, email_verified, created, last_sign_in)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (key) DO UPDATE SET email = EXCLUDED.email, email_verified = EXCLUDED.email_verified, last_sign_in = EXCLUDED.last_sign_in
		RETURNING a.created`,
		a.Key(), a.Namespace, a.Subject, a.Email, a.EmailVerified, a.Created, a.LastSignIn).Scan(&a.Created)
	a.Created = a.Created.UTC()
	return a, err
}

func (p *pg) account(key string) (Account, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	var a Account
	err := p.pool.QueryRow(ctx, `SELECT namespace, subject, email, email_verified, created, last_sign_in FROM auth_accounts WHERE key = $1`, key).
		Scan(&a.Namespace, &a.Subject, &a.Email, &a.EmailVerified, &a.Created, &a.LastSignIn)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, false, nil
	}
	a.Created, a.LastSignIn = a.Created.UTC(), a.LastSignIn.UTC()
	return a, err == nil, err
}

const bindingColumns = `factory, account, principal, owner, created`

func scanBinding(row pgx.Row) (Binding, error) {
	var b Binding
	err := row.Scan(&b.Factory, &b.Account, &b.Principal, &b.Owner, &b.Created)
	b.Created = b.Created.UTC()
	return b, err
}

func (p *pg) binding(keys []string, account string) (Binding, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	b, err := scanBinding(p.pool.QueryRow(ctx, `SELECT `+bindingColumns+` FROM auth_bindings WHERE account = $1 AND ($2::text[] IS NULL OR factory = ANY($2)) ORDER BY factory DESC LIMIT 1`, account, keys))
	if errors.Is(err, pgx.ErrNoRows) {
		return Binding{}, false, nil
	}
	return b, err == nil, err
}

func (p *pg) bindings(keys []string) ([]Binding, error) {
	return p.queryBindings(`SELECT `+bindingColumns+` FROM auth_bindings WHERE $1::text[] IS NULL OR factory = ANY($1) ORDER BY account, factory`, keys)
}

func (p *pg) bindingsOf(account string) ([]Binding, error) {
	return p.queryBindings(`SELECT `+bindingColumns+` FROM auth_bindings WHERE account = $1 ORDER BY factory`, account)
}

func (p *pg) queryBindings(q string, args ...any) ([]Binding, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Binding
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (p *pg) bindOwner(b Binding) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tag, err := p.pool.Exec(ctx, `INSERT INTO auth_bindings (factory, account, principal, owner, created) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
		b.Factory, b.Account, b.Principal, b.Owner, ts(b.Created))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (p *pg) putGrant(bucket, id string, g Grant) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_grants (digest, bucket, account, kind, principal, host, item, epoch, dispatcher, parent, grant_id, created, expires, factory) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		id, bucket, g.Account, g.Kind, g.Principal, g.Host, g.Item, int64(g.Epoch), g.Dispatcher, g.Parent, g.GrantID, ts(g.Created), ts(g.Expires), g.Factory)
	return err
}

const grantColumns = `digest, account, kind, principal, host, item, epoch, dispatcher, parent, grant_id, created, expires, factory`

func scanGrant(row pgx.Row) (TokenRecord, error) {
	var r TokenRecord
	var epoch int64
	err := row.Scan(&r.ID, &r.Account, &r.Kind, &r.Principal, &r.Host, &r.Item, &epoch, &r.Dispatcher, &r.Parent, &r.GrantID, &r.Created, &r.Expires, &r.Factory)
	r.Epoch = uint64(epoch)
	r.Created, r.Expires = r.Created.UTC(), r.Expires.UTC()
	return r, err
}

func (p *pg) grant(bucket, id string) (Grant, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	r, err := scanGrant(p.pool.QueryRow(ctx, `SELECT `+grantColumns+` FROM auth_grants WHERE digest = $1 AND bucket = $2`, id, bucket))
	if errors.Is(err, pgx.ErrNoRows) {
		return Grant{}, false, nil
	}
	return r.Grant, err == nil, err
}

func (p *pg) grants(bucket string) ([]TokenRecord, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	rows, err := p.pool.Query(ctx, `SELECT `+grantColumns+` FROM auth_grants WHERE bucket = $1 ORDER BY created, digest`, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TokenRecord
	for rows.Next() {
		r, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *pg) deleteGrant(bucket, id string) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tag, err := p.pool.Exec(ctx, `DELETE FROM auth_grants WHERE digest = $1 AND bucket = $2`, id, bucket)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (p *pg) putSignIn(g GrantRecord) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_signin_grants (id, account, principal, kind, host, created, last_used, expires, client_id, client_name, factories, scope, signed_in, approved, factory)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO UPDATE SET principal = EXCLUDED.principal, last_used = EXCLUDED.last_used, factories = EXCLUDED.factories`,
		g.ID, g.Account, g.Principal, g.Kind, g.Host, ts(g.Created), ts(g.LastUsed), nullTS(g.Expires), g.ClientID, g.ClientName, texts(g.Factories), g.Scope, nullTS(g.SignedIn), nullTS(g.Approved), g.Factory)
	return err
}

func texts(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func list(v []string) []string {
	if len(v) == 0 {
		return nil
	}
	return v
}

const signInColumns = `id, account, principal, kind, host, created, last_used, expires, client_id, client_name, factories, scope, signed_in, approved, factory`

func scanSignIn(row pgx.Row) (GrantRecord, error) {
	var (
		g                           GrantRecord
		expires, signedIn, approved *time.Time
	)
	err := row.Scan(&g.ID, &g.Account, &g.Principal, &g.Kind, &g.Host, &g.Created, &g.LastUsed, &expires, &g.ClientID, &g.ClientName, &g.Factories, &g.Scope, &signedIn, &approved, &g.Factory)
	g.Created, g.LastUsed, g.Expires, g.Factories = g.Created.UTC(), g.LastUsed.UTC(), fromNull(expires), list(g.Factories)
	g.SignedIn, g.Approved = fromNull(signedIn), fromNull(approved)
	return g, err
}

func (p *pg) signIn(id string) (GrantRecord, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	g, err := scanSignIn(p.pool.QueryRow(ctx, `SELECT `+signInColumns+` FROM auth_signin_grants WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return GrantRecord{}, false, nil
	}
	return g, err == nil, err
}

func (p *pg) signIns() ([]GrantRecord, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	rows, err := p.pool.Query(ctx, `SELECT `+signInColumns+` FROM auth_signin_grants ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GrantRecord
	for rows.Next() {
		g, err := scanSignIn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (p *pg) touchSignIn(id string, at time.Time) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `UPDATE auth_signin_grants SET last_used = $2 WHERE id = $1`, id, ts(at))
	return err
}

func (p *pg) putRefresh(id string, r Refresh) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_refresh (digest, grant_id, created, expires, rotated) VALUES ($1, $2, $3, $4, $5)`,
		id, r.Grant, ts(r.Created), ts(r.Expires), nullTS(r.Rotated))
	return err
}

func scanRefresh(row pgx.Row) (Refresh, error) {
	var (
		r       Refresh
		rotated *time.Time
	)
	err := row.Scan(&r.Grant, &r.Created, &r.Expires, &rotated)
	r.Created, r.Expires, r.Rotated = r.Created.UTC(), r.Expires.UTC(), fromNull(rotated)
	return r, err
}

func (p *pg) refresh(id string) (Refresh, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	r, err := scanRefresh(p.pool.QueryRow(ctx, `SELECT grant_id, created, expires, rotated FROM auth_refresh WHERE digest = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Refresh{}, false, nil
	}
	return r, err == nil, err
}

// rotateRefresh locks the row, so of concurrent redemptions, on one
// machine or several, exactly one sees it unrotated.
func (p *pg) rotateRefresh(id string, at time.Time) (Refresh, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	r, err := scanRefresh(p.pool.QueryRow(ctx, `WITH old AS (SELECT digest, grant_id, created, expires, rotated FROM auth_refresh WHERE digest = $1 FOR UPDATE)
		UPDATE auth_refresh r SET rotated = coalesce(old.rotated, $2) FROM old WHERE r.digest = old.digest
		RETURNING old.grant_id, old.created, old.expires, old.rotated`, id, ts(at)))
	if errors.Is(err, pgx.ErrNoRows) {
		return Refresh{}, false, nil
	}
	return r, err == nil, err
}

func (p *pg) revokeSignIn(id string) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM auth_signin_grants WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_grants WHERE bucket = 'tokens' AND grant_id = $1`, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_refresh WHERE grant_id = $1`, id); err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, tx.Commit(ctx)
}

func (p *pg) pruneSignIns(now time.Time) error {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		`DELETE FROM auth_grants WHERE bucket = 'tokens' AND grant_id <> '' AND expires <= $1`,
		`DELETE FROM auth_refresh WHERE expires <= $1`,
		`DELETE FROM auth_signin_grants g WHERE NOT EXISTS (SELECT 1 FROM auth_grants t WHERE t.bucket = 'tokens' AND t.grant_id = g.id AND t.expires > $1)
			AND NOT EXISTS (SELECT 1 FROM auth_refresh r WHERE r.grant_id = g.id AND r.expires > $1)`,
	} {
		if _, err := tx.Exec(ctx, q, ts(now)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (p *pg) grantOf(bucket, id string) (string, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	q := `SELECT grant_id FROM auth_grants WHERE bucket = 'tokens' AND digest = $1`
	if bucket == bucketRefresh {
		q = `SELECT grant_id FROM auth_refresh WHERE digest = $1`
	}
	var g string
	err := p.pool.QueryRow(ctx, q, id).Scan(&g)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return g, err == nil && g != "", err
}

func (p *pg) putCode(id string, c Code) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_codes (digest, account, client_id, redirect_uri, resource, code_challenge, created, expires, client_name, factories, scope)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		id, c.Account, c.ClientID, c.RedirectURI, c.Resource, c.Challenge, ts(c.Created), ts(c.Expires), c.ClientName, texts(c.Factories), c.Scope)
	return err
}

func (p *pg) takeCode(id string) (Code, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	var c Code
	err := p.pool.QueryRow(ctx, `DELETE FROM auth_codes WHERE digest = $1 RETURNING account, client_id, redirect_uri, resource, code_challenge, created, expires, client_name, factories, scope`, id).
		Scan(&c.Account, &c.ClientID, &c.RedirectURI, &c.Resource, &c.Challenge, &c.Created, &c.Expires, &c.ClientName, &c.Factories, &c.Scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return Code{}, false, nil
	}
	if err != nil {
		return Code{}, false, err
	}
	c.Created, c.Expires, c.Factories = c.Created.UTC(), c.Expires.UTC(), list(c.Factories)
	return c, true, nil
}

func (p *pg) devices(fn func(deviceTx) error) error {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockDevices); err != nil {
		return err
	}
	if err := fn(&pgDevices{ctx: ctx, tx: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// pgDevices is the device requests of one transaction holding lockDevices.
type pgDevices struct {
	ctx context.Context
	tx  pgx.Tx
}

func (d *pgDevices) purge(now time.Time) error {
	if _, err := d.tx.Exec(d.ctx, `DELETE FROM auth_device_requests WHERE expires + interval '1 minute' <= $1`, ts(now)); err != nil {
		return err
	}
	_, err := d.tx.Exec(d.ctx, `DELETE FROM auth_device_failures
		WHERE (locked IS NULL AND first <= $2) OR (locked IS NOT NULL AND locked <= $1)`,
		ts(now), ts(now.Add(-DeviceLockout)))
	return err
}

func (d *pgDevices) count() (int, error) {
	var n int
	err := d.tx.QueryRow(d.ctx, `SELECT count(*) FROM auth_device_requests`).Scan(&n)
	return n, err
}

const deviceColumns = `digest, user_code, principal, host, expires, interval_ns, last_poll, state, account, granted, signed_in, approved, factory`

func scanDevice(row pgx.Row) (string, deviceRequest, error) {
	var (
		key      string
		r        deviceRequest
		interval int64
		lastPoll *time.Time
		state    int16
		signedIn *time.Time
		approved *time.Time
	)
	err := row.Scan(&key, &r.UserCode, &r.Principal, &r.Host, &r.Expires, &interval, &lastPoll, &state, &r.Account, &r.Granted, &signedIn, &approved, &r.Factory)
	r.Expires, r.Interval, r.LastPoll, r.State = r.Expires.UTC(), time.Duration(interval), fromNull(lastPoll), deviceState(state)
	r.SignedIn, r.Approved = fromNull(signedIn), fromNull(approved)
	return key, r, err
}

func (d *pgDevices) get(key string) (deviceRequest, bool, error) {
	_, r, err := scanDevice(d.tx.QueryRow(d.ctx, `SELECT `+deviceColumns+` FROM auth_device_requests WHERE digest = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return deviceRequest{}, false, nil
	}
	return r, err == nil, err
}

// byUserCode looks a code up by its SHA-256, so the lookup's timing says
// nothing about how much of a guess matched.
func (d *pgDevices) byUserCode(code string, now time.Time) (string, deviceRequest, bool, error) {
	if code == "" {
		return "", deviceRequest{}, false, nil
	}
	key, r, err := scanDevice(d.tx.QueryRow(d.ctx, `SELECT `+deviceColumns+` FROM auth_device_requests
		WHERE user_code_digest = $1 AND state = $2 AND expires > $3 LIMIT 1`, digest(code), int16(devicePending), ts(now)))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", deviceRequest{}, false, nil
	}
	return key, r, err == nil, err
}

func (d *pgDevices) put(key string, r deviceRequest) error {
	_, err := d.tx.Exec(d.ctx, `INSERT INTO auth_device_requests (digest, user_code_digest, user_code, principal, host, expires, interval_ns, last_poll, state, account, granted, signed_in, approved, factory)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (digest) DO UPDATE SET user_code_digest = EXCLUDED.user_code_digest, user_code = EXCLUDED.user_code,
			principal = EXCLUDED.principal, host = EXCLUDED.host, expires = EXCLUDED.expires, interval_ns = EXCLUDED.interval_ns,
			last_poll = EXCLUDED.last_poll, state = EXCLUDED.state, account = EXCLUDED.account, granted = EXCLUDED.granted,
			signed_in = EXCLUDED.signed_in, approved = EXCLUDED.approved, factory = EXCLUDED.factory`,
		key, digest(r.UserCode), r.UserCode, r.Principal, r.Host, ts(r.Expires), int64(r.Interval), nullTS(r.LastPoll), int16(r.State), r.Account, r.Granted, nullTS(r.SignedIn), nullTS(r.Approved), r.Factory)
	return err
}

func (d *pgDevices) remove(key string) error {
	_, err := d.tx.Exec(d.ctx, `DELETE FROM auth_device_requests WHERE digest = $1`, key)
	return err
}

func (d *pgDevices) failures(key string) (failures, bool, error) {
	var (
		f      failures
		locked *time.Time
	)
	err := d.tx.QueryRow(d.ctx, `SELECT count, first, locked FROM auth_device_failures WHERE key = $1`, key).Scan(&f.Count, &f.First, &locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return failures{}, false, nil
	}
	f.First, f.Locked = f.First.UTC(), fromNull(locked)
	return f, err == nil, err
}

func (d *pgDevices) putFailures(key string, f failures) error {
	_, err := d.tx.Exec(d.ctx, `INSERT INTO auth_device_failures (key, count, first, locked) VALUES ($1, $2, $3, $4)
		ON CONFLICT (key) DO UPDATE SET count = EXCLUDED.count, first = EXCLUDED.first, locked = EXCLUDED.locked`,
		key, f.Count, ts(f.First), nullTS(f.Locked))
	return err
}

func (p *pg) putInvitation(id string, inv Invitation) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_invitations (digest, principal, invited_by, created, expires, factory) VALUES ($1, $2, $3, $4, $5, $6)`,
		id, inv.Principal, inv.InvitedBy, ts(inv.Created), ts(inv.Expires), inv.Factory)
	return err
}

func (p *pg) redeemInvitation(id, account string, now time.Time, ok func(string) bool) (Binding, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Binding{}, err
	}
	defer tx.Rollback(ctx)
	var (
		factory   string
		principal string
		expires   time.Time
		accepted  *time.Time
	)
	err = tx.QueryRow(ctx, `SELECT factory, principal, expires, accepted FROM auth_invitations WHERE digest = $1 FOR UPDATE`, id).Scan(&factory, &principal, &expires, &accepted)
	if errors.Is(err, pgx.ErrNoRows) {
		return Binding{}, ErrInvitationInvalid
	}
	if err != nil {
		return Binding{}, err
	}
	if accepted != nil || !now.Before(expires) || ok != nil && !ok(factory) {
		return Binding{}, ErrInvitationInvalid
	}
	b := Binding{Factory: factory, Account: account, Principal: principal, Created: ts(now)}
	tag, err := tx.Exec(ctx, `INSERT INTO auth_bindings (factory, account, principal, owner, created) VALUES ($1, $2, $3, false, $4) ON CONFLICT DO NOTHING`,
		b.Factory, b.Account, b.Principal, b.Created)
	if err != nil {
		return Binding{}, err
	}
	if tag.RowsAffected() != 1 {
		var accountBound bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_bindings WHERE account = $1 AND factory = $2)`, account, factory).Scan(&accountBound); err != nil {
			return Binding{}, err
		}
		if accountBound {
			return Binding{}, ErrAccountBound
		}
		return Binding{}, ErrPrincipalBound
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_invitations SET accepted = $2, account = $3 WHERE digest = $1`, id, b.Created, account); err != nil {
		return Binding{}, err
	}
	return b, tx.Commit(ctx)
}

func (p *pg) unbind(keys []string, principal string) (Binding, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	b, err := scanBinding(p.pool.QueryRow(ctx, `DELETE FROM auth_bindings WHERE ctid = (SELECT ctid FROM auth_bindings WHERE principal = $1 AND ($2::text[] IS NULL OR factory = ANY($2)) LIMIT 1) RETURNING `+bindingColumns, principal, keys))
	if errors.Is(err, pgx.ErrNoRows) {
		return Binding{}, false, nil
	}
	return b, err == nil, err
}

// adopt pins the factory whose rows name none to id, unless one is pinned
// already, and gives the rows written before factories were named to the
// pinned factory, under the migration lock, so machines starting together
// adopt them once. A binding is adopted unless that factory already binds
// its account or principal. It returns the pinned factory.
func (p *pg) adopt(id string) (string, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockMigrate); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_legacy_factory (factory) VALUES ($1) ON CONFLICT DO NOTHING`, id); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT factory FROM auth_legacy_factory`).Scan(&id); err != nil {
		return "", err
	}
	for _, q := range []string{
		`UPDATE auth_bindings b SET factory = $1 WHERE factory = '' AND NOT EXISTS (SELECT 1 FROM auth_bindings o
			WHERE o.factory = $1 AND (o.account = b.account OR o.principal = b.principal OR o.owner AND b.owner))`,
		`UPDATE auth_grants SET factory = $1 WHERE factory = '' AND bucket = 'tokens'`,
		`UPDATE auth_signin_grants SET factory = $1 WHERE factory = ''`,
		`UPDATE auth_device_requests SET factory = $1 WHERE factory = ''`,
		`UPDATE auth_invitations SET factory = $1 WHERE factory = ''`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return "", err
		}
	}
	return id, tx.Commit(ctx)
}

func (p *pg) registerClient(c MCPClient, max int, idle time.Time) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockClients); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_mcp_clients WHERE last_used <= $1`, ts(idle)); err != nil {
		return false, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM auth_mcp_clients`).Scan(&n); err != nil {
		return false, err
	}
	if n >= max {
		return false, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_mcp_clients (id, name, redirect_uris, grant_types, source, created, last_used) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		c.ID, c.Name, texts(c.RedirectURIs), texts(c.GrantTypes), c.Source, ts(c.Created), ts(c.LastUsed)); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (p *pg) client(id string) (MCPClient, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	var c MCPClient
	err := p.pool.QueryRow(ctx, `SELECT id, name, redirect_uris, grant_types, source, created, last_used FROM auth_mcp_clients WHERE id = $1`, id).
		Scan(&c.ID, &c.Name, &c.RedirectURIs, &c.GrantTypes, &c.Source, &c.Created, &c.LastUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return MCPClient{}, false, nil
	}
	c.Created, c.LastUsed = c.Created.UTC(), c.LastUsed.UTC()
	return c, err == nil, err
}

func (p *pg) touchClient(id string, at time.Time) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `UPDATE auth_mcp_clients SET last_used = $2 WHERE id = $1`, id, ts(at))
	return err
}

func (p *pg) putRevoked(r RevokedGrant) error {
	ctx, cancel := p.ctx()
	defer cancel()
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_revoked_grants (id, account, client_id, client_name, factories, scope, created, revoked) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING`,
		r.ID, r.Account, r.ClientID, r.ClientName, texts(r.Factories), r.Scope, ts(r.Created), ts(r.Revoked))
	return err
}

func (p *pg) revokedGrants() ([]RevokedGrant, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	rows, err := p.pool.Query(ctx, `SELECT id, account, client_id, client_name, factories, scope, created, revoked FROM auth_revoked_grants ORDER BY revoked, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RevokedGrant
	for rows.Next() {
		var r RevokedGrant
		if err := rows.Scan(&r.ID, &r.Account, &r.ClientID, &r.ClientName, &r.Factories, &r.Scope, &r.Created, &r.Revoked); err != nil {
			return nil, err
		}
		r.Created, r.Revoked, r.Factories = r.Created.UTC(), r.Revoked.UTC(), list(r.Factories)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *pg) putNote(kind, key string, body []byte, expires, now time.Time) error {
	ctx, cancel := p.ctx()
	defer cancel()
	if _, err := p.pool.Exec(ctx, `DELETE FROM auth_notes WHERE kind = $1 AND expires <= $2`, kind, ts(now)); err != nil {
		return err
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO auth_notes (kind, key, body, expires) VALUES ($1, $2, $3, $4)
		ON CONFLICT (kind, key) DO UPDATE SET body = EXCLUDED.body, expires = EXCLUDED.expires`,
		kind, key, body, nullTS(expires))
	return err
}

func (p *pg) note(kind, key string, now time.Time, take bool) ([]byte, bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	query := `SELECT body, expires FROM auth_notes WHERE kind = $1 AND key = $2`
	if take {
		query = `DELETE FROM auth_notes WHERE kind = $1 AND key = $2 RETURNING body, expires`
	}
	var body []byte
	var expires *time.Time
	err := p.pool.QueryRow(ctx, query, kind, key).Scan(&body, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if live(fromNull(expires), now) {
		return body, true, nil
	}
	if !take {
		if _, err := p.pool.Exec(ctx, `DELETE FROM auth_notes WHERE kind = $1 AND key = $2 AND expires <= $3`, kind, key, ts(now)); err != nil {
			return nil, false, err
		}
	}
	return nil, false, nil
}

func (p *pg) attempt(kind, source string, now time.Time, window time.Duration, max int) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, lockAttempt, kind+" "+source); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_attempts WHERE kind = $1 AND at <= $2`, kind, ts(now.Add(-window))); err != nil {
		return false, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM auth_attempts WHERE kind = $1 AND source = $2`, kind, source).Scan(&n); err != nil {
		return false, err
	}
	allowed := n < max
	if allowed {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_attempts (kind, source, at) VALUES ($1, $2, $3)`, kind, source, ts(now)); err != nil {
			return false, err
		}
	}
	return allowed, tx.Commit(ctx)
}
