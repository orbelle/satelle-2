package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Version struct {
	Tables string
	Rights []string
	Lowest int
}

type Versions []Version

var firstRights = []string{"credentials.account SELECT", "credentials.hash SELECT", "events INSERT", "events SELECT", "factories INSERT", "factories SELECT", "version SELECT"}

var Schema = Versions{{Lowest: 1, Rights: firstRights, Tables: `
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
`}, {Lowest: 1, Rights: append([]string{"credentials.factory SELECT"}, firstRights...), Tables: `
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
`}}

type plain string

func (p plain) Error() string { return string(p) }

func cause(err error) error {
	var refused *pgconn.PgError
	var said plain
	switch {
	case errors.As(err, &refused) && refused.Code[:2] == "28":
		return plain("the database refuses the login (SQLSTATE " + refused.Code + ")")
	case errors.As(err, &refused):
		return plain(refused.Message + " (SQLSTATE " + refused.Code + ")")
	case errors.As(err, &said):
		return said
	case errors.Is(err, context.DeadlineExceeded):
		return plain("the database took too long")
	}
	return plain("the database does not answer")
}

func connect(ctx context.Context, address string, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, plain("it is not the address of a Postgres database")
	}
	config.ConnConfig.Tracer = tracer
	return pgxpool.NewWithConfig(ctx, config)
}

func (v Versions) fits(at, lowest int) error {
	if at < len(v) {
		return plain(fmt.Sprintf("the schema cloud is at version %d, and this program needs %d, which satelle-server makes when it starts", at, len(v)))
	}
	if lowest > len(v) {
		return plain(fmt.Sprintf("the schema cloud is at version %d, which needs a program of version %d or later, and this program is of version %d", at, lowest, len(v)))
	}
	return nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func versionOf(ctx context.Context, q querier) (at, lowest int, err error) {
	err = q.QueryRow(ctx, "SELECT coalesce(max(version), 0), coalesce(max((to_jsonb(v)->>'lowest')::integer), max(version), 0) FROM cloud.version v").Scan(&at, &lowest)
	return at, lowest, err
}

func known(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	at, lowest, err := versionOf(ctx, pool)
	if err != nil {
		return 0, cause(err)
	}
	return at, Schema.fits(at, lowest)
}
