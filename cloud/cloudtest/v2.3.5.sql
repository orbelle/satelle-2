CREATE SCHEMA cloud;
CREATE TABLE cloud.version (version integer NOT NULL);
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
INSERT INTO cloud.version (version) VALUES (2);
INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-ann', 'ann@example.com', 'ann');
INSERT INTO cloud.credentials (hash, account, machine) VALUES (sha256('the token of v2.3.5'), 1, 'nuc');
INSERT INTO cloud.factories (account, name) VALUES (1, 'trial');
GRANT USAGE ON SCHEMA cloud TO SERVER_ROLE, HUB_ROLE;
GRANT SELECT ON cloud.version TO SERVER_ROLE, HUB_ROLE;
GRANT SELECT, INSERT, UPDATE, DELETE ON cloud.accounts, cloud.sessions, cloud.devices, cloud.credentials, cloud.keys TO SERVER_ROLE;
GRANT SELECT, INSERT ON cloud.key_sign_ins TO SERVER_ROLE;
GRANT SELECT, INSERT, DELETE ON cloud.challenges TO SERVER_ROLE;
GRANT SELECT ON cloud.factories, cloud.events TO SERVER_ROLE;
GRANT SELECT (hash, account, factory) ON cloud.credentials TO HUB_ROLE;
GRANT SELECT, INSERT ON cloud.factories, cloud.events TO HUB_ROLE;
