package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const Command = "satelle-hub migrate --server-role ROLE --hub-role ROLE"

type Version struct {
	Tables string
	Rights string
	Lowest int
}

type Versions []Version

var Schema = Versions{{Lowest: 1, Tables: `
CREATE TABLE cloud.accounts (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	namespace text NOT NULL,
	subject text NOT NULL,
	email text NOT NULL,
	principal text NOT NULL UNIQUE,
	UNIQUE (namespace, subject)
);
CREATE TABLE cloud.sessions (
	hash bytea PRIMARY KEY,
	account bigint NOT NULL REFERENCES cloud.accounts,
	expires timestamptz NOT NULL
);
CREATE TABLE cloud.devices (
	code bytea PRIMARY KEY,
	word bytea NOT NULL UNIQUE,
	machine text NOT NULL,
	account bigint REFERENCES cloud.accounts,
	refused boolean NOT NULL DEFAULT false,
	expires timestamptz NOT NULL
);
CREATE TABLE cloud.credentials (
	hash bytea PRIMARY KEY,
	account bigint NOT NULL REFERENCES cloud.accounts,
	machine text NOT NULL,
	made timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE cloud.factories (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	account bigint NOT NULL REFERENCES cloud.accounts,
	name text NOT NULL,
	UNIQUE (account, name)
);
CREATE TABLE cloud.events (
	factory bigint NOT NULL REFERENCES cloud.factories,
	sequence bigint NOT NULL,
	hash text NOT NULL,
	event text NOT NULL,
	PRIMARY KEY (factory, sequence)
);
`, Rights: `
GRANT SELECT, INSERT, UPDATE, DELETE ON cloud.accounts, cloud.sessions, cloud.devices, cloud.credentials TO %[1]s;
GRANT SELECT ON cloud.factories, cloud.events TO %[1]s;
GRANT SELECT (hash, account) ON cloud.credentials TO %[2]s;
GRANT SELECT, INSERT ON cloud.factories, cloud.events TO %[2]s;
`}, {Lowest: 1, Tables: `
CREATE TABLE cloud.keys (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	account bigint NOT NULL REFERENCES cloud.accounts,
	name text NOT NULL,
	fingerprint text NOT NULL UNIQUE,
	public bytea NOT NULL,
	factory text NOT NULL,
	machine text NOT NULL,
	word bytea UNIQUE,
	expires timestamptz NOT NULL,
	refused boolean NOT NULL DEFAULT false,
	made timestamptz,
	revoked timestamptz
);
CREATE UNIQUE INDEX keys_in_use ON cloud.keys (account, name) WHERE made IS NOT NULL AND revoked IS NULL;
CREATE TABLE cloud.key_sign_ins (
	key bigint NOT NULL REFERENCES cloud.keys,
	account bigint NOT NULL REFERENCES cloud.accounts,
	machine text NOT NULL,
	at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX key_sign_ins_of ON cloud.key_sign_ins (key, at);
CREATE TABLE cloud.challenges (
	value bytea PRIMARY KEY,
	expires timestamptz NOT NULL
);
ALTER TABLE cloud.credentials ADD COLUMN key bigint REFERENCES cloud.keys, ADD COLUMN factory text NOT NULL DEFAULT '';
`, Rights: `
GRANT SELECT, INSERT, UPDATE, DELETE ON cloud.accounts, cloud.sessions, cloud.devices, cloud.credentials, cloud.keys TO %[1]s;
GRANT SELECT, INSERT ON cloud.key_sign_ins TO %[1]s;
GRANT SELECT, INSERT, DELETE ON cloud.challenges TO %[1]s;
GRANT SELECT ON cloud.factories, cloud.events TO %[1]s;
GRANT SELECT (hash, account, factory) ON cloud.credentials TO %[2]s;
GRANT SELECT, INSERT ON cloud.factories, cloud.events TO %[2]s;
`}, {Lowest: 2, Tables: `
ALTER TABLE cloud.devices ADD COLUMN signed text NOT NULL DEFAULT 'person';
ALTER TABLE cloud.credentials
	ADD COLUMN id bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
	ADD COLUMN signed text NOT NULL DEFAULT 'person' CHECK (signed IN ('person', 'key', 'device'));
UPDATE cloud.credentials SET signed = 'key' WHERE key IS NOT NULL;
CREATE TABLE cloud.hosts (
	factory bigint NOT NULL REFERENCES cloud.factories,
	host bigint NOT NULL REFERENCES cloud.credentials (id) ON DELETE CASCADE,
	seen timestamptz NOT NULL,
	serves timestamptz NOT NULL,
	handed boolean NOT NULL DEFAULT false,
	aside jsonb NOT NULL DEFAULT '[]',
	PRIMARY KEY (factory, host)
);
CREATE INDEX ON cloud.hosts (host);
CREATE TABLE cloud.primes (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	term bigint NOT NULL CHECK (term > 0),
	host bigint REFERENCES cloud.credentials (id) ON DELETE SET NULL,
	until timestamptz NOT NULL
);
CREATE INDEX ON cloud.primes (host);
CREATE FUNCTION cloud.one_prime() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.term < OLD.term OR NEW.host IS DISTINCT FROM OLD.host AND NEW.host IS NOT NULL
		AND (NEW.term = OLD.term OR OLD.host IS NOT NULL AND OLD.until > clock_timestamp()) THEN
		RAISE EXCEPTION 'another host is prime, or the number does not rise' USING ERRCODE = 'SP001';
	END IF;
	RETURN NEW;
END $$;
CREATE TRIGGER one_prime BEFORE UPDATE ON cloud.primes FOR EACH ROW EXECUTE FUNCTION cloud.one_prime();
ALTER TABLE cloud.events ADD COLUMN term bigint NOT NULL DEFAULT 0, ADD COLUMN host bigint;
CREATE FUNCTION cloud.only_prime() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.term = 0 AND NEW.host IS NULL AND NOT EXISTS (SELECT FROM cloud.primes WHERE factory = NEW.factory) THEN
		RETURN NEW;
	END IF;
	PERFORM FROM cloud.primes WHERE factory = NEW.factory AND term = NEW.term AND host = NEW.host AND until > clock_timestamp() FOR SHARE;
	IF NOT FOUND THEN
		RAISE EXCEPTION 'the event is not from the prime' USING ERRCODE = 'SP001';
	END IF;
	RETURN NEW;
END $$;
CREATE TRIGGER only_prime BEFORE INSERT ON cloud.events FOR EACH ROW EXECUTE FUNCTION cloud.only_prime();
`, Rights: `
GRANT SELECT, INSERT, UPDATE, DELETE ON cloud.accounts, cloud.sessions, cloud.devices, cloud.credentials, cloud.keys TO %[1]s;
GRANT SELECT, INSERT ON cloud.key_sign_ins TO %[1]s;
GRANT SELECT, INSERT, DELETE ON cloud.challenges TO %[1]s;
GRANT SELECT ON cloud.factories, cloud.events, cloud.hosts, cloud.primes TO %[1]s;
GRANT SELECT (id, hash, account, machine, signed, factory) ON cloud.credentials TO %[2]s;
GRANT SELECT, INSERT ON cloud.factories, cloud.events TO %[2]s;
GRANT SELECT, INSERT, UPDATE ON cloud.hosts, cloud.primes TO %[2]s;
`}}

const common = `
REVOKE ALL ON ALL TABLES IN SCHEMA cloud FROM %[1]s, %[2]s;
REVOKE ALL ON SCHEMA cloud FROM %[1]s, %[2]s;
GRANT USAGE ON SCHEMA cloud TO %[1]s, %[2]s;
GRANT SELECT ON cloud.version TO %[1]s, %[2]s;
`

const migrating = 7305805931

func connect(ctx context.Context, address string, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, errors.New("it is not the address of a Postgres database")
	}
	config.ConnConfig.Tracer = tracer
	return pgxpool.NewWithConfig(ctx, config)
}

func (s Versions) Migrate(ctx context.Context, address, serverRole, hubRole string) (int, error) {
	pool, err := connect(ctx, address, nil)
	if err != nil {
		return 0, err
	}
	defer pool.Close()
	at := 0
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var user string
		if err := tx.QueryRow(ctx, "SELECT current_user FROM pg_advisory_xact_lock($1)", int64(migrating)).Scan(&user); err != nil {
			return err
		}
		if serverRole == hubRole || serverRole == user || hubRole == user {
			return fmt.Errorf("the role of the server (%s), the role of the hub (%s) and the role that migrates (%s) must be three", serverRole, hubRole, user)
		}
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS cloud; CREATE TABLE IF NOT EXISTS cloud.version (version integer NOT NULL)"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM cloud.version").Scan(&at); err != nil {
			return err
		}
		if at > len(s) {
			return fmt.Errorf("the schema is at version %d, and this program knows %d: use the newer satelle-hub", at, len(s))
		}
		for ; at < len(s); at++ {
			if _, err := tx.Exec(ctx, s[at].Tables); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "ALTER TABLE cloud.version ADD COLUMN IF NOT EXISTS lowest integer; DELETE FROM cloud.version"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO cloud.version (version, lowest) VALUES ($1, $2)", at, s[at-1].Lowest); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, fmt.Sprintf(common+s[at-1].Rights, pgx.Identifier{serverRole}.Sanitize(), pgx.Identifier{hubRole}.Sanitize()))
		return err
	})
	return at, err
}

func known(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	var at, lowest int
	err := pool.QueryRow(ctx, `SELECT coalesce(max(version), 0), coalesce(max((to_jsonb(v)->>'lowest')::integer), max(version), 0) FROM cloud.version v`).Scan(&at, &lowest)
	var refused *pgconn.PgError
	if errors.As(err, &refused) && (refused.Code == "42P01" || refused.Code == "3F000" || refused.Code == "42501") {
		return 0, fmt.Errorf("the schema cloud is not ready for this service (%s): run %s", refused.Message, Command)
	}
	if err != nil {
		return 0, err
	}
	if at < len(Schema) {
		return at, fmt.Errorf("the schema cloud is at version %d, and this program needs %d: run %s", at, len(Schema), Command)
	}
	if lowest > len(Schema) {
		return at, fmt.Errorf("the schema cloud is at version %d, which needs a program of version %d or later, and this program is of version %d: start a newer release, which has run %s", at, lowest, len(Schema), Command)
	}
	return at, nil
}

func open(ctx context.Context, address string, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	pool, err := connect(ctx, address, tracer)
	if err != nil {
		return nil, err
	}
	if _, err := known(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}
