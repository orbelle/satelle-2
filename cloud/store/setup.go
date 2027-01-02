package store

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
)

type Setup struct {
	Address     string
	Owner       Owner
	HubLogin    string
	HubPassword string

	Checks       []ed25519.PublicKey
	CheckFactory string
}

type check struct{ what, repair string }

var (
	reached  = check{"the database can be reached", "give it the address, login and password of a database that answers this machine"}
	writable = check{"the login may write in the schema cloud", "give it the login that owns the schema cloud, or on a new database one with the right CREATE on the database, and a database that takes writes"}
	familiar = check{"the schema cloud is one that this program knows", "deploy a satelle-server that knows it, or give it the database that belongs to this one"}
	unlocked = check{"the schema cloud can be changed while the services work", "end what holds it and start this server again; the release before goes on serving"}
)

var mentioned = regexp.MustCompile(`cloud\.(\w+)`)

const (
	settingUp   = 7305805931
	claiming    = settingUp + 1
	denied      = "42501"
	badPassword = "28P01"
	inUse       = "55P03"

	limit  = 10 * time.Second
	bite   = 1500 * time.Millisecond
	breath = 500 * time.Millisecond
)

func (v Versions) SetUp(ctx context.Context, s Setup, tracer pgx.QueryTracer, log cloud.Log) (*pgxpool.Pool, error) {
	began, at := time.Now(), reached
	var before, after int
	pool, err := connect(ctx, s.Address, tracer)
	if err == nil {
		err = pool.Ping(ctx)
	}
	until := time.Now().Add(limit)
	if err == nil {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
			if err := turn(ctx, tx, settingUp, until); err != nil {
				return err
			}
			at = writable
			if err := own(ctx, tx, until); err != nil {
				return err
			}
			at = familiar
			if before, after, err = v.migrate(ctx, tx, until); err != nil || before > len(v) {
				return err
			}
			return s.hub(ctx, tx, v[after-1].Rights, log)
		})
	}
	if err == nil {
		err = s.Owner.claim(ctx, pool, until)
	}
	var held waited
	if errors.As(err, &held) {
		at, err = unlocked, held.by(ctx, pool)
	}
	if err != nil {
		if pool != nil {
			pool.Close()
		}
		return nil, fmt.Errorf("the check that %s failed: %w; to repair it, %s", at.what, cause(err), at.repair)
	}
	log.Printf("the database is ready: the schema cloud was at version %d and is at version %d, after %s", before, after, time.Since(began).Round(time.Millisecond))
	return pool, nil
}

func lock(ctx context.Context, tx pgx.Tx, which int64) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", which)
	return err
}

func within(ctx context.Context, tx pgx.Tx, wait time.Duration, do func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL lock_timeout = %d", max(1, wait.Milliseconds()))); err != nil {
			return err
		}
		if err := do(tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SET LOCAL lock_timeout TO DEFAULT")
		return err
	})
}

func busy(err error) bool {
	var refused *pgconn.PgError
	return errors.As(err, &refused) && refused.Code == inUse
}

func turn(ctx context.Context, tx pgx.Tx, which int64, until time.Time) error {
	err := within(ctx, tx, time.Until(until), func(tx pgx.Tx) error { return lock(ctx, tx, which) })
	if busy(err) {
		return waited{number: which}
	}
	return err
}

func free(ctx context.Context, tx pgx.Tx, tables []string, until time.Time) error {
	for len(tables) != 0 {
		at := -1
		err := within(ctx, tx, min(bite, time.Until(until)), func(tx pgx.Tx) error {
			all, how := &pgx.Batch{}, ""
			got := func(pgconn.CommandTag) error { at++; return nil }
			all.Queue("SELECT pg_advisory_xact_lock($1)", claiming).Exec(got)
			for _, table := range tables {
				all.Queue("LOCK TABLE " + pgx.Identifier{"cloud", table}.Sanitize() + " IN ACCESS EXCLUSIVE MODE" + how).Exec(got)
				how = " NOWAIT"
			}
			return tx.SendBatch(ctx, all).Close()
		})
		if !busy(err) {
			return err
		}
		if time.Until(until) <= 0 {
			if at < 0 {
				return waited{number: claiming}
			}
			return waited{table: tables[at]}
		}
		if at > 0 {
			tables[0], tables[at] = tables[at], tables[0]
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(breath, time.Until(until))):
		}
	}
	return nil
}

type waited struct {
	table  string
	number int64
}

func (w waited) Error() string {
	if w.table != "" {
		return fmt.Sprintf("it waited %s for cloud.%s", limit, w.table)
	}
	return fmt.Sprintf("it waited %s for the advisory lock %d", limit, w.number)
}

func (w waited) by(ctx context.Context, pool *pgxpool.Pool) error {
	var holders string
	err := pool.QueryRow(ctx, `SELECT coalesce(string_agg(DISTINCT coalesce('the login ' || usename, backend_type, 'another program') || ' holds in process ' || pid, ' and '), '')
		FROM pg_locks l JOIN pg_stat_activity USING (pid) WHERE granted AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
		AND CASE locktype WHEN 'relation' THEN relation = to_regclass('cloud.' || quote_ident($1))
			WHEN 'advisory' THEN $1 = '' AND objsubid = 1 AND classid::bigint << 32 | objid::bigint = $2 END`, w.table, w.number).Scan(&holders)
	switch {
	case err != nil:
		return plain(w.Error() + ", and the database did not say what holds it")
	case holders == "":
		return plain(w.Error() + ", which nothing holds any more")
	}
	return plain(w.Error() + ", which " + holders)
}

func tables(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, "SELECT relname::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind IN ('r', 'p') ORDER BY relname")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func own(ctx context.Context, tx pgx.Tx, until time.Time) error {
	var there bool
	if err := tx.QueryRow(ctx, "SELECT to_regnamespace('cloud') IS NOT NULL").Scan(&there); err != nil {
		return err
	}
	if !there {
		if _, err := tx.Exec(ctx, "CREATE SCHEMA cloud"); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT 'SCHEMA cloud' FROM pg_namespace WHERE nspname = 'cloud' AND nspowner <> (SELECT oid FROM pg_roles WHERE rolname = current_user)
		UNION ALL SELECT 'TABLE ' || oid::regclass FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r' 
			AND relowner <> (SELECT oid FROM pg_roles WHERE rolname = current_user)`)
	if err != nil {
		return err
	}
	others, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if slices.ContainsFunc(others, func(other string) bool { return strings.HasPrefix(other, "TABLE ") }) {
		all, err := tables(ctx, tx)
		if err != nil {
			return err
		}
		if err := free(ctx, tx, all, until); err != nil {
			return err
		}
	}
	for _, other := range others {
		if _, err := tx.Exec(ctx, "ALTER "+other+" OWNER TO CURRENT_USER"); err != nil {
			return err
		}
	}
	trial, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	if _, err := trial.Exec(ctx, "CREATE TABLE cloud.trial (written integer); INSERT INTO cloud.trial VALUES (1)"); err != nil {
		return err
	}
	return trial.Rollback(ctx)
}

func (v Versions) migrate(ctx context.Context, tx pgx.Tx, until time.Time) (before, after int, err error) {
	var there, bounded bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('cloud.version') IS NOT NULL,
		EXISTS (SELECT FROM pg_attribute WHERE attrelid = to_regclass('cloud.version') AND attname = 'lowest')`).Scan(&there, &bounded); err != nil {
		return 0, 0, err
	}
	if !there {
		if _, err := tx.Exec(ctx, "CREATE TABLE cloud.version (version integer NOT NULL, lowest integer)"); err != nil {
			return 0, 0, err
		}
		bounded = true
	}
	before, lowest, err := versionOf(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	if before > len(v) || before == len(v) && bounded {
		return before, before, v.fits(before, lowest)
	}
	touched := map[string]bool{"version": !bounded}
	for _, next := range v[before:] {
		for _, name := range mentioned.FindAllStringSubmatch(next.Tables, -1) {
			touched[name[1]] = true
		}
	}
	all, err := tables(ctx, tx)
	if err != nil {
		return before, before, err
	}
	if err := free(ctx, tx, slices.DeleteFunc(all, func(table string) bool { return !touched[table] }), until); err != nil {
		return before, before, err
	}
	if !bounded {
		if _, err := tx.Exec(ctx, "ALTER TABLE cloud.version ADD COLUMN lowest integer"); err != nil {
			return before, before, err
		}
	}
	for _, next := range v[before:] {
		if _, err := tx.Exec(ctx, next.Tables); err != nil {
			return before, before, err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM cloud.version"); err != nil {
		return before, before, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.version (version, lowest) VALUES ($1, $2)", len(v), v[len(v)-1].Lowest)
	return before, len(v), err
}

func (s Setup) hub(ctx context.Context, tx pgx.Tx, rights []string, log cloud.Log) error {
	var same, there, may bool
	if s.HubLogin == "" {
		return nil
	}
	if err := tx.QueryRow(ctx, "SELECT current_user = $1 OR session_user = $1", s.HubLogin).Scan(&same); err != nil || same {
		return err
	}
	look := func() error {
		err := tx.QueryRow(ctx, "SELECT rolcanlogin FROM pg_roles WHERE rolname = $1", s.HubLogin).Scan(&may)
		if there = err == nil; errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if err := look(); err != nil {
		return err
	}
	if !there || !may || s.differs(ctx, tx.Conn().Config()) {
		if err := s.login(ctx, tx, there); err != nil {
			log.Printf("the server did not set up the login of the hub, and the hub may use the login of the server: %v", cause(err))
		}
		if err := look(); err != nil {
			return err
		}
	}
	if !there {
		return nil
	}
	return grant(ctx, tx, s.HubLogin, rights)
}

func (s Setup) differs(ctx context.Context, as *pgx.ConnConfig) bool {
	as.User, as.Password, as.Tracer = s.HubLogin, s.HubPassword, nil
	conn, err := pgx.ConnectConfig(ctx, as)
	if err == nil {
		conn.Close(ctx)
	}
	var refused *pgconn.PgError
	return errors.As(err, &refused) && refused.Code == badPassword
}

func (s Setup) login(ctx context.Context, tx pgx.Tx, there bool) error {
	rows, err := tx.Query(ctx, `SELECT rolname FROM pg_roles WHERE (rolcreaterole OR rolsuper)
		AND pg_has_role(current_user, oid, CASE WHEN current_setting('server_version_num')::integer >= 160000 THEN 'SET' ELSE 'MEMBER' END)
		ORDER BY rolname = current_user DESC, rolsuper, rolname`)
	if err != nil {
		return err
	}
	makers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(makers) == 0 {
		return plain("neither the login of the server nor a role that it may switch to has the right CREATEROLE")
	}
	verifier, err := scram(s.HubPassword)
	if err != nil {
		return err
	}
	act, right := "CREATE", "CREATEROLE"
	if there {
		act, right = "ALTER", "ADMIN on the login of the hub"
	}
	for _, maker := range makers {
		err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{maker}.Sanitize()); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, act+" ROLE "+pgx.Identifier{s.HubLogin}.Sanitize()+" LOGIN PASSWORD '"+verifier+"'"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "RESET ROLE")
			return err
		})
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != denied {
			return err
		}
	}
	return plain("neither the login of the server nor a role that it may switch to has the right " + right)
}

func scram(password string) (string, error) {
	const rounds = 4096
	salt := make([]byte, 16)
	rand.Read(salt)
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	key := func(use string) []byte {
		mac := hmac.New(sha256.New, salted)
		mac.Write([]byte(use))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(key("Client Key"))
	text := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, text(salt), text(stored[:]), text(key("Server Key"))), nil
}

func grant(ctx context.Context, tx pgx.Tx, login string, rights []string) error {
	rows, err := tx.Query(ctx, `WITH hub AS (SELECT oid FROM pg_roles WHERE rolname = $1)
		SELECT n.nspname || ' ' || a.privilege_type FROM pg_namespace n, aclexplode(n.nspacl) a, hub WHERE n.nspname = 'cloud' AND a.grantee = hub.oid
		UNION ALL SELECT c.relname || ' ' || a.privilege_type FROM pg_class c, aclexplode(c.relacl) a, hub
			WHERE c.relnamespace = 'cloud'::regnamespace AND a.grantee = hub.oid
		UNION ALL SELECT c.relname || '.' || t.attname || ' ' || a.privilege_type FROM pg_class c JOIN pg_attribute t ON t.attrelid = c.oid, aclexplode(t.attacl) a, hub
			WHERE c.relnamespace = 'cloud'::regnamespace AND a.grantee = hub.oid`, login)
	if err != nil {
		return err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	wanted := append([]string{"cloud USAGE"}, rights...)
	slices.Sort(wanted)
	if slices.Sort(held); slices.Equal(held, wanted) {
		return nil
	}
	hub := pgx.Identifier{login}.Sanitize()
	statements := []string{"REVOKE ALL ON ALL TABLES IN SCHEMA cloud FROM " + hub, "REVOKE ALL ON SCHEMA cloud FROM " + hub, "GRANT USAGE ON SCHEMA cloud TO " + hub}
	for _, right := range rights {
		of, may, _ := strings.Cut(right, " ")
		table, column, narrow := strings.Cut(of, ".")
		if narrow {
			may += " (" + column + ")"
		}
		statements = append(statements, "GRANT "+may+" ON cloud."+table+" TO "+hub)
	}
	_, err = tx.Exec(ctx, strings.Join(statements, ";"))
	return err
}
