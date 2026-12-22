CREATE SCHEMA cloud;
CREATE TABLE cloud.version (version integer NOT NULL);
INSERT INTO cloud.version VALUES (1);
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
