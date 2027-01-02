package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

type Version struct {
	Tables string
	Rights []string
	Lowest int
}

type Versions []Version

var firstRights = []string{"credentials.account SELECT", "credentials.hash SELECT", "events INSERT", "events SELECT", "factories INSERT", "factories SELECT", "version SELECT"}

var primeRights = append([]string{"credentials.factory SELECT", "credentials.id SELECT", "credentials.machine SELECT", "credentials.signed SELECT",
	"hosts INSERT", "hosts SELECT", "hosts UPDATE", "primes INSERT", "primes SELECT", "primes UPDATE"}, firstRights...)

var leaseRights = append([]string{"leases DELETE", "leases INSERT", "leases SELECT", "leases UPDATE"}, primeRights...)

var actRights = append([]string{"acts SELECT", "acts.event UPDATE", "acts.handed UPDATE"}, leaseRights...)

var orderRights = append([]string{"orders DELETE", "orders INSERT", "orders SELECT", "orders UPDATE"}, actRights...)

var passRights = append([]string{"credentials.expires SELECT"}, orderRights...)

var memberRights = append([]string{"credentials.makes SELECT", "described INSERT", "described SELECT", "described UPDATE", "members SELECT"}, passRights...)

var mailRights = append([]string{"letters INSERT", "mails SELECT", "mails UPDATE"}, memberRights...)

var dutyRights = append([]string{"accounts.id SELECT", "accounts.principal SELECT"}, mailRights...)
var outgoingRights = append([]string{"outgoing INSERT"}, dutyRights...)

var keyRights = append([]string{"credentials.key SELECT", "keys.id SELECT", "keys.unconfirmed SELECT", "keys.used SELECT", "keys.used UPDATE"}, outgoingRights...)

var copyRights = append([]string{"copies DELETE", "copies INSERT", "copies SELECT", "copies UPDATE", "copy_lines DELETE", "copy_lines INSERT", "copy_lines SELECT"}, keyRights...)

var contentRights = append([]string{"detached.act SELECT", "detached.factory SELECT", "detached.n SELECT", "detached.sha256 SELECT"}, copyRights...)

var liveRights = append([]string{"live INSERT", "live SELECT", "live UPDATE", "live_items INSERT", "live_items SELECT", "live_items UPDATE", "live_revisions INSERT", "live_revisions SELECT", "live_revisions UPDATE",
	"live_schedules INSERT", "live_schedules SELECT", "live_schedules UPDATE", "live_sets INSERT", "live_sets SELECT", "live_sets UPDATE"}, contentRights...)

var checkRights = append([]string{"check_sessions.expires SELECT", "check_sessions.factory SELECT", "check_sessions.hash SELECT"}, liveRights...)

var asideNote = isOneOf("host.set-aside", "host.not-taken", "host.seen")

func isOneOf(operations ...string) string {
	var each []string
	for _, name := range operations {
		each = append(each, `strpos(event, '"Operation":"`+name+`"') > 0`)
	}
	return "(" + strings.Join(each, " OR ") + ")"
}

var questionRights = append([]string{"live_events INSERT", "live_events SELECT"}, checkRights...)
var sectionRights = append([]string{"live_sections INSERT", "live_sections SELECT", "live_sections UPDATE", "live_strays INSERT", "live_strays SELECT", "live_strays UPDATE",
	"live_troubles INSERT", "live_troubles SELECT", "live_troubles UPDATE", "live_values DELETE", "live_values INSERT", "live_values SELECT", "live_values UPDATE"}, questionRights...)

var sessionRights = append([]string{"session_records INSERT", "session_records SELECT", "session_records UPDATE"}, sectionRights...)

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
`}, {Lowest: 2, Rights: primeRights, Tables: `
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
	IF NEW.term < OLD.term
		OR NEW.host IS NOT NULL AND NEW.term = OLD.term AND (NEW.host IS DISTINCT FROM OLD.host OR OLD.until <= clock_timestamp())
		OR NEW.host IS DISTINCT FROM OLD.host AND NEW.host IS NOT NULL AND OLD.host IS NOT NULL AND OLD.until > clock_timestamp() THEN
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
`}, {Lowest: 2, Rights: leaseRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN offer jsonb NOT NULL DEFAULT 'null';
CREATE TABLE cloud.leases (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	event bigint NOT NULL,
	turn integer NOT NULL,
	host bigint NOT NULL REFERENCES cloud.credentials (id) ON DELETE CASCADE,
	until timestamptz NOT NULL,
	result text NOT NULL DEFAULT '',
	UNIQUE (factory, event, turn)
);
CREATE INDEX ON cloud.leases (host);
`}, {Lowest: 2, Rights: actRights, Tables: `
CREATE TABLE cloud.acts (
	factory bigint NOT NULL REFERENCES cloud.factories,
	id text NOT NULL,
	account bigint NOT NULL REFERENCES cloud.accounts,
	principal text NOT NULL,
	subject text NOT NULL,
	made timestamptz NOT NULL DEFAULT clock_timestamp(),
	act jsonb NOT NULL,
	handed boolean NOT NULL DEFAULT false,
	back timestamptz,
	event bigint,
	PRIMARY KEY (factory, id)
);
CREATE INDEX ON cloud.acts (factory) WHERE event IS NULL;
CREATE INDEX ON cloud.acts (factory, subject, made);
`}, {Lowest: 2, Rights: actRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN version text NOT NULL DEFAULT '', ADD COLUMN agents jsonb NOT NULL DEFAULT 'null';
`}, {Lowest: 2, Rights: actRights, Tables: `
ALTER TABLE cloud.keys ADD COLUMN work boolean NOT NULL DEFAULT false;
`}, {Lowest: 2, Rights: actRights, Tables: `
CREATE TABLE cloud.clients (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	account bigint NOT NULL REFERENCES cloud.accounts,
	name text NOT NULL,
	client text NOT NULL,
	redirect text NOT NULL,
	challenge text NOT NULL,
	code bytea UNIQUE,
	token bytea UNIQUE,
	refresh bytea UNIQUE,
	spent bytea,
	expires timestamptz NOT NULL,
	until timestamptz NOT NULL,
	made timestamptz NOT NULL DEFAULT now(),
	renewed timestamptz NOT NULL DEFAULT now()
);
`}, {Lowest: 2, Rights: orderRights, Tables: `
CREATE TABLE cloud.orders (
	factory bigint NOT NULL REFERENCES cloud.factories,
	id text NOT NULL,
	made timestamptz NOT NULL DEFAULT clock_timestamp(),
	until timestamptz NOT NULL,
	asked jsonb NOT NULL,
	answer jsonb,
	PRIMARY KEY (factory, id)
);
`}, {Lowest: 2, Rights: orderRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN grace timestamptz;
`}, {Lowest: 2, Rights: orderRights, Tables: `
ALTER TABLE cloud.acts ADD COLUMN client bigint, ADD COLUMN person text NOT NULL DEFAULT '', ADD COLUMN back_by text NOT NULL DEFAULT '';
CREATE TABLE cloud.proposals (
	factory bigint NOT NULL REFERENCES cloud.factories,
	id text NOT NULL,
	account bigint NOT NULL REFERENCES cloud.accounts,
	client bigint NOT NULL,
	principal text NOT NULL,
	person text NOT NULL,
	subject text NOT NULL,
	act jsonb NOT NULL,
	made timestamptz NOT NULL DEFAULT clock_timestamp(),
	back timestamptz,
	back_by text NOT NULL DEFAULT '',
	PRIMARY KEY (factory, id)
);
CREATE INDEX ON cloud.proposals (factory, subject);
CREATE TABLE cloud.client_factories (
	client bigint NOT NULL REFERENCES cloud.clients ON DELETE CASCADE,
	factory bigint NOT NULL REFERENCES cloud.factories,
	made timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (client, factory)
);
`}, {Lowest: 2, Rights: passRights, Tables: `
CREATE TABLE cloud.passes (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	hash bytea NOT NULL UNIQUE,
	factory bigint NOT NULL REFERENCES cloud.factories,
	remote text NOT NULL,
	host bigint NOT NULL,
	machine text NOT NULL,
	made timestamptz NOT NULL DEFAULT now(),
	expires timestamptz NOT NULL,
	ends timestamptz NOT NULL,
	used timestamptz,
	ended timestamptz
);
CREATE INDEX ON cloud.passes (factory, remote);
ALTER TABLE cloud.credentials ADD COLUMN pass bigint REFERENCES cloud.passes, ADD COLUMN expires timestamptz;
`}, {Lowest: 2, Rights: memberRights, Tables: `
CREATE TABLE cloud.members (
	factory bigint NOT NULL REFERENCES cloud.factories,
	account bigint NOT NULL REFERENCES cloud.accounts,
	name text NOT NULL,
	role text NOT NULL,
	joined timestamptz NOT NULL DEFAULT clock_timestamp(),
	ended timestamptz,
	PRIMARY KEY (factory, account),
	UNIQUE (factory, name)
);
CREATE INDEX ON cloud.members (account);
CREATE TABLE cloud.invitations (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	hash bytea NOT NULL UNIQUE,
	address text NOT NULL,
	name text NOT NULL,
	role text NOT NULL,
	by text NOT NULL,
	made timestamptz NOT NULL DEFAULT clock_timestamp(),
	expires timestamptz NOT NULL,
	used timestamptz,
	ended timestamptz
);
CREATE INDEX ON cloud.invitations (factory);
CREATE INDEX ON cloud.invitations (lower(btrim(address)));
CREATE TABLE cloud.described (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	sequence bigint NOT NULL,
	roles json,
	people json
);
INSERT INTO cloud.described (factory, sequence, roles, people)
	SELECT factory, sequence, set->'Roles', set->'People' FROM (
		SELECT DISTINCT ON (factory) factory, sequence, (event::json->>'Evidence')::json->'Set' AS set FROM cloud.events
		WHERE event LIKE '%"Operation":"` + staff.Applied + `"%' ORDER BY factory, sequence DESC) applied;
ALTER TABLE cloud.credentials ADD COLUMN makes boolean NOT NULL DEFAULT true;
`}, {Lowest: 2, Rights: memberRights, Tables: `
CREATE TABLE cloud.visits (
	factory bigint NOT NULL REFERENCES cloud.factories,
	account bigint NOT NULL REFERENCES cloud.accounts,
	at timestamptz NOT NULL,
	PRIMARY KEY (factory, account)
);
`}, {Lowest: 2, Rights: memberRights, Tables: `
ALTER TABLE cloud.members ADD COLUMN service boolean NOT NULL DEFAULT false, ADD COLUMN key bytea UNIQUE;
`}, {Lowest: 2, Rights: mailRights, Tables: `
CREATE TABLE cloud.addresses (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	name text NOT NULL UNIQUE,
	since timestamptz NOT NULL DEFAULT clock_timestamp(),
	ended timestamptz
);
CREATE TABLE cloud.mails (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	mail text NOT NULL,
	message_id text NOT NULL,
	sender text NOT NULL,
	proven boolean NOT NULL,
	subject text NOT NULL,
	text text NOT NULL,
	at timestamptz NOT NULL,
	state text NOT NULL CHECK (state IN ('sent', 'taken', 'held', 'dropped')),
	held timestamptz,
	why text NOT NULL DEFAULT '',
	by text NOT NULL DEFAULT '',
	act text NOT NULL DEFAULT '',
	first text NOT NULL DEFAULT '',
	item text NOT NULL DEFAULT '',
	UNIQUE (factory, mail)
);
CREATE INDEX ON cloud.mails (factory, state, at);
CREATE INDEX ON cloud.mails (factory, message_id);
CREATE INDEX ON cloud.mails (factory, act) WHERE state = 'sent';
CREATE INDEX ON cloud.mails (held) WHERE state = 'held';
CREATE TABLE cloud.letters (
	factory bigint NOT NULL REFERENCES cloud.factories,
	message_id text NOT NULL,
	item text NOT NULL,
	reader text NOT NULL,
	PRIMARY KEY (factory, message_id)
);
CREATE TABLE cloud.post (
	one boolean PRIMARY KEY DEFAULT true CHECK (one),
	mark timestamptz NOT NULL
);
`}, {Lowest: 2, Rights: dutyRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN does text NOT NULL DEFAULT '';
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.outgoing (
	factory bigint NOT NULL REFERENCES cloud.factories,
	message bigint NOT NULL,
	item text NOT NULL,
	by_person boolean NOT NULL,
	state text NOT NULL DEFAULT 'written',
	act text NOT NULL DEFAULT '',
	key text UNIQUE,
	mail text,
	address text NOT NULL DEFAULT '',
	reader text NOT NULL DEFAULT '',
	next timestamptz NOT NULL DEFAULT clock_timestamp(),
	unsure timestamptz,
	posted timestamptz,
	stood timestamptz,
	why text NOT NULL DEFAULT '',
	PRIMARY KEY (factory, message)
);
CREATE INDEX ON cloud.outgoing (factory, message) WHERE state IN ('written', 'waits');
CREATE INDEX ON cloud.outgoing (factory, item);
CREATE TABLE cloud.stopped (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	address text NOT NULL,
	why text NOT NULL,
	at timestamptz NOT NULL,
	UNIQUE (factory, address)
);
ALTER TABLE cloud.post ADD COLUMN pause timestamptz, ADD COLUMN paused text NOT NULL DEFAULT '';
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.slack (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	team text NOT NULL,
	name text NOT NULL,
	bot text NOT NULL,
	key bytea NOT NULL,
	read bigint NOT NULL,
	holder text NOT NULL DEFAULT '',
	until timestamptz NOT NULL DEFAULT 'epoch',
	next timestamptz NOT NULL DEFAULT 'epoch',
	tries integer NOT NULL DEFAULT 0,
	fault text NOT NULL DEFAULT '',
	since timestamptz,
	stopped boolean NOT NULL DEFAULT false
);
CREATE TABLE cloud.slack_channels (
	team text NOT NULL,
	channel text NOT NULL,
	factory bigint NOT NULL REFERENCES cloud.factories,
	name text NOT NULL,
	PRIMARY KEY (team, channel)
);
CREATE INDEX ON cloud.slack_channels (factory);
CREATE TABLE cloud.slack_threads (
	team text NOT NULL,
	channel text NOT NULL,
	thread text NOT NULL,
	factory bigint NOT NULL REFERENCES cloud.factories,
	act text NOT NULL,
	raiser text NOT NULL,
	request text NOT NULL DEFAULT '',
	PRIMARY KEY (team, channel, thread)
);
CREATE INDEX ON cloud.slack_threads (factory, act);
CREATE INDEX ON cloud.slack_threads (factory, request);
CREATE TABLE cloud.slack_words (
	team text NOT NULL,
	channel text NOT NULL,
	ts text NOT NULL,
	factory bigint NOT NULL REFERENCES cloud.factories,
	thread text NOT NULL,
	person text NOT NULL,
	text text NOT NULL,
	acts text[] NOT NULL DEFAULT '{}',
	done timestamptz,
	PRIMARY KEY (team, channel, ts)
);
CREATE INDEX ON cloud.slack_words (factory);
CREATE TABLE cloud.slack_posts (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	channel text NOT NULL,
	thread text NOT NULL,
	text text NOT NULL,
	request text NOT NULL DEFAULT '',
	message bigint NOT NULL DEFAULT 0,
	tried timestamptz
);
CREATE INDEX ON cloud.slack_posts (factory, id);
CREATE TABLE cloud.slack_strangers (
	factory bigint NOT NULL REFERENCES cloud.factories,
	person text NOT NULL,
	PRIMARY KEY (factory, person)
);
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.cleared (
	factory bigint NOT NULL REFERENCES cloud.factories,
	account bigint NOT NULL REFERENCES cloud.accounts,
	key text NOT NULL,
	level smallint NOT NULL,
	made timestamptz NOT NULL DEFAULT clock_timestamp(),
	PRIMARY KEY (factory, account, key)
);
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.issues (
	factory bigint NOT NULL REFERENCES cloud.factories,
	id text NOT NULL,
	key text NOT NULL,
	kind text NOT NULL,
	place text NOT NULL,
	words text NOT NULL,
	level smallint NOT NULL,
	began timestamptz NOT NULL DEFAULT clock_timestamp(),
	ended timestamptz,
	PRIMARY KEY (factory, id)
);
CREATE UNIQUE INDEX ON cloud.issues (factory, key) WHERE ended IS NULL;
CREATE INDEX ON cloud.issues (factory, ended);
CREATE TABLE cloud.issue_entries (
	n bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	factory bigint NOT NULL,
	issue text NOT NULL,
	at timestamptz NOT NULL DEFAULT clock_timestamp(),
	what text NOT NULL,
	level smallint NOT NULL,
	account bigint REFERENCES cloud.accounts,
	who text NOT NULL DEFAULT '',
	FOREIGN KEY (factory, issue) REFERENCES cloud.issues ON DELETE CASCADE
);
CREATE INDEX ON cloud.issue_entries (factory, issue, n);
CREATE TABLE cloud.issue_turns (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	turn bigint NOT NULL
);
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
ALTER TABLE cloud.passes ADD COLUMN refused timestamptz;
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.github (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	installation bigint NOT NULL,
	owner text NOT NULL
);
CREATE TABLE cloud.github_repositories (
	repository bigint PRIMARY KEY,
	factory bigint NOT NULL REFERENCES cloud.factories,
	name text NOT NULL
);
CREATE INDEX ON cloud.github_repositories (factory);
CREATE TABLE cloud.github_offers (
	factory bigint NOT NULL REFERENCES cloud.factories,
	browser bytea NOT NULL,
	installation bigint NOT NULL,
	owner text NOT NULL,
	until timestamptz NOT NULL,
	PRIMARY KEY (factory, browser, installation)
);
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN removed timestamptz;
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
ALTER TABLE cloud.github ADD COLUMN label text NOT NULL DEFAULT 'request';
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN attachments boolean NOT NULL DEFAULT false;
`}, {Lowest: 2, Rights: outgoingRights, Tables: `
CREATE TABLE cloud.detached (
	factory bigint NOT NULL REFERENCES cloud.factories,
	act text NOT NULL,
	n integer NOT NULL,
	sha256 text NOT NULL,
	account bigint NOT NULL REFERENCES cloud.accounts,
	principal text NOT NULL,
	detach jsonb NOT NULL,
	at timestamptz NOT NULL DEFAULT clock_timestamp(),
	sent boolean NOT NULL,
	gone timestamptz,
	tried timestamptz,
	tries integer NOT NULL DEFAULT 0,
	next timestamptz NOT NULL DEFAULT clock_timestamp(),
	PRIMARY KEY (factory, act, n),
	FOREIGN KEY (factory, act) REFERENCES cloud.acts
);
CREATE INDEX ON cloud.detached (factory, sha256);
CREATE INDEX ON cloud.detached (next) WHERE gone IS NULL OR NOT sent;
CREATE INDEX ON cloud.acts (factory) WHERE act->'attachments' IS NOT NULL;
`}, {Lowest: 2, Rights: keyRights, Tables: `
ALTER TABLE cloud.factories ADD COLUMN keys boolean NOT NULL DEFAULT false;
ALTER TABLE cloud.keys ADD COLUMN unconfirmed bigint REFERENCES cloud.factories, ADD COLUMN used timestamptz;
`}, {Lowest: 2, Rights: keyRights, Tables: `
ALTER TABLE cloud.orders ADD COLUMN host bigint, ADD COLUMN command json, ADD COLUMN handed boolean NOT NULL DEFAULT false, ADD COLUMN withdrawn boolean NOT NULL DEFAULT false;
ALTER TABLE cloud.hosts ADD COLUMN commands boolean NOT NULL DEFAULT false;
`}, {Lowest: 2, Rights: keyRights, Tables: `
CREATE TABLE cloud.states (
	factory bigint NOT NULL REFERENCES cloud.factories ON DELETE CASCADE,
	form text NOT NULL,
	sequence bigint NOT NULL DEFAULT 0,
	hash text NOT NULL DEFAULT '',
	made boolean NOT NULL DEFAULT false,
	remake boolean NOT NULL DEFAULT false,
	rest bytea,
	aside bytea,
	stopped bigint NOT NULL DEFAULT 0,
	fault text NOT NULL DEFAULT '',
	program text NOT NULL DEFAULT '',
	numbers bytea,
	counted bigint NOT NULL DEFAULT 0,
	digest text NOT NULL DEFAULT '',
	worked timestamptz,
	changed timestamptz NOT NULL DEFAULT clock_timestamp(),
	PRIMARY KEY (factory, form)
);
CREATE TABLE cloud.state_items (
	factory bigint NOT NULL,
	form text NOT NULL,
	id text NOT NULL,
	place bigint NOT NULL,
	held boolean NOT NULL,
	small boolean NOT NULL,
	brief bytea NOT NULL,
	body bytea NOT NULL,
	side bytea NOT NULL,
	stays bytea NOT NULL,
	ended boolean NOT NULL,
	seq bigint NOT NULL,
	entered timestamptz NOT NULL,
	raised timestamptz NOT NULL,
	first timestamptz NOT NULL,
	stood timestamptz NOT NULL,
	checked timestamptz,
	work boolean NOT NULL,
	task boolean NOT NULL,
	nothing boolean NOT NULL,
	finished boolean NOT NULL,
	lands boolean NOT NULL,
	breached boolean NOT NULL,
	talks boolean NOT NULL,
	title text NOT NULL,
	stands text NOT NULL,
	flow text NOT NULL,
	category text NOT NULL,
	repository text NOT NULL,
	schedule text NOT NULL,
	alert text NOT NULL,
	source text NOT NULL,
	words text NOT NULL,
	homes text[] NOT NULL,
	tags text[] NOT NULL,
	people text[] NOT NULL,
	writers text[] NOT NULL,
	visited text[] NOT NULL,
	PRIMARY KEY (factory, form, id),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE UNIQUE INDEX ON cloud.state_items (factory, form, place);
CREATE INDEX ON cloud.state_items (factory, form) WHERE held;
CREATE INDEX ON cloud.state_items (factory, form, seq) WHERE ended;
CREATE INDEX ON cloud.state_items (factory, form, entered);
CREATE INDEX ON cloud.state_items (factory, form, stood);
CREATE INDEX ON cloud.state_items (factory, form, flow, place);
CREATE INDEX ON cloud.state_items (factory, form, checked) WHERE checked IS NOT NULL;
CREATE INDEX ON cloud.state_items (factory, form, schedule, place) WHERE schedule <> '';
CREATE INDEX ON cloud.state_items (factory, form, alert, place) WHERE alert <> '';
CREATE INDEX ON cloud.state_items USING gin (people);
CREATE INDEX ON cloud.state_items USING gin (tags);
CREATE TABLE cloud.state_sets (
	factory bigint NOT NULL,
	form text NOT NULL,
	version text NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, version),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE TABLE cloud.state_acts (
	factory bigint NOT NULL,
	form text NOT NULL,
	id text NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, id),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE TABLE cloud.state_troubles (
	factory bigint NOT NULL,
	form text NOT NULL,
	id bigint NOT NULL,
	ended timestamptz,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, id),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE INDEX ON cloud.state_troubles (factory, form, ended);
CREATE TABLE cloud.state_strays (
	factory bigint NOT NULL,
	form text NOT NULL,
	event bigint NOT NULL,
	reached timestamptz NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, event),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE INDEX ON cloud.state_strays (factory, form, reached);
`}, {Lowest: 2, Rights: keyRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN chosen boolean NOT NULL DEFAULT false;
`}, {Lowest: 2, Rights: keyRights, Tables: `
CREATE INDEX hosts_heard ON cloud.hosts (factory, (rtrim(offer->>'session', 'Z') COLLATE "C") DESC, host)
	WHERE removed IS NULL AND offer->>'session' ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$';
`}, {Lowest: 2, Rights: keyRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN lost timestamptz NOT NULL DEFAULT 'epoch';
`}, {Lowest: 2, Rights: copyRights, Tables: `
CREATE TABLE cloud.copies (
	name text NOT NULL,
	copy text NOT NULL,
	heard timestamptz NOT NULL,
	health jsonb NOT NULL,
	figures text NOT NULL,
	PRIMARY KEY (name, copy)
);
CREATE TABLE cloud.copy_lines (
	name text NOT NULL,
	copy text NOT NULL,
	at timestamptz NOT NULL,
	n bigint NOT NULL,
	text text NOT NULL,
	PRIMARY KEY (name, copy, at, n),
	FOREIGN KEY (name, copy) REFERENCES cloud.copies ON DELETE CASCADE
);
`}, {Lowest: 2, Rights: contentRights}, {Lowest: 2, Rights: contentRights, Tables: `
CREATE TABLE cloud.forms (
	form text PRIMARY KEY,
	layout text NOT NULL,
	since timestamptz NOT NULL DEFAULT clock_timestamp()
);
`}, {Lowest: 2, Rights: contentRights, Tables: `
ALTER TABLE cloud.states ADD COLUMN menu bytea, ADD COLUMN until timestamptz NOT NULL DEFAULT 'epoch';
CREATE TABLE cloud.state_rows (
	factory bigint NOT NULL,
	form text NOT NULL,
	list text NOT NULL,
	at bigint NOT NULL,
	key text NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, list, at),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE INDEX ON cloud.state_rows (factory, form, key);
CREATE TABLE cloud.state_lines (
	factory bigint NOT NULL,
	form text NOT NULL,
	act text NOT NULL,
	about text NOT NULL,
	open boolean NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (factory, form, act),
	FOREIGN KEY (factory, form) REFERENCES cloud.states ON DELETE CASCADE
);
CREATE INDEX ON cloud.state_lines (factory, form) WHERE open;
CREATE INDEX ON cloud.acts (factory, event);
`}, {Lowest: 2, Rights: contentRights, Tables: `
ALTER TABLE cloud.members ADD COLUMN reader boolean NOT NULL DEFAULT false;
CREATE TABLE cloud.readings (
	hash bytea PRIMARY KEY,
	key bytea NOT NULL,
	expires timestamptz NOT NULL
);
`}, {Lowest: 2, Rights: liveRights, Tables: `
CREATE TABLE cloud.live (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	sequence bigint NOT NULL,
	hash text NOT NULL,
	at timestamptz NOT NULL,
	version text NOT NULL,
	places bigint NOT NULL,
	placed integer NOT NULL,
	worked bigint NOT NULL,
	crowd bigint NOT NULL,
	state jsonb NOT NULL,
	filled timestamptz,
	filling timestamptz,
	written_by integer NOT NULL,
	stopped bigint,
	fault text,
	program text
) WITH (fillfactor = 50);
CREATE TABLE cloud.live_items (
	factory bigint NOT NULL REFERENCES cloud.live,
	id text NOT NULL,
	place bigint NOT NULL,
	raised timestamptz NOT NULL,
	open boolean NOT NULL,
	asks boolean NOT NULL,
	ended boolean NOT NULL,
	finished boolean NOT NULL,
	closed bigint,
	stands text NOT NULL,
	entered timestamptz NOT NULL,
	flow text NOT NULL,
	version text NOT NULL,
	category text NOT NULL,
	tags text[] NOT NULL,
	title text NOT NULL,
	repository text NOT NULL,
	carrier text NOT NULL,
	revision text NOT NULL,
	revised bigint,
	worded bigint NOT NULL,
	first timestamptz,
	work boolean NOT NULL,
	task boolean NOT NULL,
	schedule text NOT NULL,
	alert text NOT NULL,
	people text[] NOT NULL,
	nothing boolean NOT NULL,
	source text NOT NULL,
	lands boolean NOT NULL,
	homes text[] NOT NULL,
	writers text[] NOT NULL,
	words text NOT NULL,
	state jsonb NOT NULL,
	event bigint NOT NULL,
	written_by integer NOT NULL,
	stopped bigint,
	fault text,
	program text,
	PRIMARY KEY (factory, id)
) WITH (fillfactor = 70);
CREATE UNIQUE INDEX ON cloud.live_items (factory, place);
CREATE INDEX ON cloud.live_items (factory) WHERE open;
CREATE INDEX ON cloud.live_items (factory) WHERE asks;
CREATE INDEX ON cloud.live_items (factory, entered) WHERE ended;
CREATE INDEX ON cloud.live_items (factory) WHERE stopped IS NOT NULL;
CREATE TABLE cloud.live_revisions (
	factory bigint NOT NULL,
	item text NOT NULL,
	event bigint NOT NULL,
	id text NOT NULL,
	base text NOT NULL,
	change text NOT NULL,
	paths text[] NOT NULL,
	PRIMARY KEY (factory, item, event, id)
);
CREATE TABLE cloud.live_schedules (
	factory bigint NOT NULL,
	name text NOT NULL,
	state jsonb NOT NULL,
	event bigint NOT NULL,
	PRIMARY KEY (factory, name)
) WITH (fillfactor = 70);
CREATE TABLE cloud.live_sets (
	factory bigint NOT NULL,
	version text NOT NULL,
	event bigint NOT NULL,
	source text NOT NULL,
	looks jsonb NOT NULL,
	PRIMARY KEY (factory, version)
);
`}, {Lowest: 2, Rights: liveRights, Tables: `
CREATE TABLE cloud.replays (
	factory bigint PRIMARY KEY REFERENCES cloud.factories,
	began timestamptz NOT NULL,
	told timestamptz NOT NULL,
	reached bigint NOT NULL,
	ended timestamptz,
	fault text NOT NULL DEFAULT ''
);
`}, {Lowest: 2, Rights: checkRights, Tables: `
CREATE TABLE cloud.checks (
	fingerprint text PRIMARY KEY,
	public bytea NOT NULL,
	factory text NOT NULL
);
CREATE TABLE cloud.check_sessions (
	hash bytea PRIMARY KEY,
	key text NOT NULL REFERENCES cloud.checks ON DELETE CASCADE,
	factory bigint NOT NULL REFERENCES cloud.factories,
	expires timestamptz NOT NULL
);
`}, {Lowest: 2, Rights: questionRights, Tables: `
CREATE TABLE cloud.live_events (
	factory bigint NOT NULL REFERENCES cloud.live,
	item text NOT NULL,
	event bigint NOT NULL,
	PRIMARY KEY (factory, item, event)
);
ALTER TABLE cloud.live ADD COLUMN named bigint;
CREATE FUNCTION cloud.told(text) RETURNS json LANGUAGE sql IMMUTABLE AS $$
	SELECT CASE WHEN strpos($1, '\u0000') = 0 THEN $1 ELSE regexp_replace($1, '(?<!\\)((?:\\\\)*)\\u0000', '\1', 'g') END::json
$$;
CREATE FUNCTION cloud.said(evidence text) RETURNS text LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
	RETURN (SELECT coalesce(nullif(CASE json_typeof(v->'Reason') WHEN 'string' THEN v->>'Reason' END, ''), nullif(CASE json_typeof(v->'Note') WHEN 'string' THEN v->>'Note' END, ''),
		CASE json_typeof(v->'Text') WHEN 'string' THEN v->>'Text' END, '') FROM cloud.told(evidence) v);
EXCEPTION WHEN data_exception THEN
	RETURN '';
END $$;
`}, {Lowest: 2, Rights: questionRights, Tables: `
CREATE INDEX ON cloud.events (factory, left(split_part(split_part(event, '"Subject":"', 2), '"', 1), 100), sequence);
`}, {Lowest: 2, Rights: questionRights, Tables: `
ALTER TABLE cloud.live ADD COLUMN turned jsonb, ADD COLUMN turned_to bigint;
CREATE INDEX ON cloud.live_items (factory, closed) WHERE ended;
DO $$
BEGIN
	EXECUTE 'ALTER TABLE cloud.live_items ALTER COLUMN state SET COMPRESSION lz4';
EXCEPTION WHEN syntax_error OR feature_not_supported THEN
	NULL;
END $$;
`}, {Lowest: 2, Rights: questionRights, Tables: "CREATE INDEX ON cloud.events (factory, sequence) WHERE " + asideNote + ";"}, {Lowest: 2, Rights: sectionRights, Tables: `
ALTER TABLE cloud.live_items ADD COLUMN tale jsonb, ADD COLUMN visited text[], ADD COLUMN stood timestamptz, ADD COLUMN checked timestamptz, ADD COLUMN breached boolean, ADD COLUMN talks boolean;
ALTER TABLE cloud.live ADD COLUMN added bigint;
CREATE INDEX ON cloud.live_items (factory) WHERE written_by < 46;
CREATE INDEX ON cloud.live_items (factory, stood);
CREATE INDEX ON cloud.live_items (factory, checked) WHERE checked IS NOT NULL;
CREATE INDEX ON cloud.live_items (factory) WHERE talks AND ended;
CREATE INDEX ON cloud.live_items (factory, flow, place);
CREATE INDEX ON cloud.live_items (factory, schedule, place) WHERE schedule <> '';
CREATE INDEX ON cloud.live_items (factory, alert, place) WHERE alert <> '';
CREATE INDEX ON cloud.live_items USING gin (people);
CREATE INDEX ON cloud.live_items USING gin (tags);
CREATE INDEX ON cloud.live_items (factory) WHERE finished;
CREATE INDEX ON cloud.live_items (factory, category, raised) WHERE work;
CREATE INDEX ON cloud.live_items (factory) WHERE nothing AND ended;
CREATE INDEX ON cloud.live_items (factory) WHERE task AND lands AND ended;
CREATE INDEX ON cloud.live_items (factory, repository, stands) WHERE work AND lands AND ended;
CREATE TABLE cloud.live_values (
	factory bigint NOT NULL REFERENCES cloud.factories,
	kind text NOT NULL,
	value text NOT NULL,
	place bigint NOT NULL,
	at bigint NOT NULL,
	PRIMARY KEY (factory, kind, value)
);
CREATE INDEX ON cloud.live_values (factory, kind, place DESC, at, value);
CREATE TABLE cloud.live_troubles (
	factory bigint NOT NULL REFERENCES cloud.factories,
	id bigint NOT NULL,
	ended timestamptz,
	state jsonb NOT NULL,
	PRIMARY KEY (factory, id)
);
CREATE INDEX ON cloud.live_troubles (factory, ended);
CREATE TABLE cloud.live_strays (
	factory bigint NOT NULL REFERENCES cloud.factories,
	event bigint NOT NULL,
	reached timestamptz NOT NULL,
	state jsonb NOT NULL,
	PRIMARY KEY (factory, event)
);
CREATE INDEX ON cloud.live_strays (factory, reached);
CREATE TABLE cloud.live_sections (
	factory bigint NOT NULL REFERENCES cloud.factories,
	section text NOT NULL,
	version bigint NOT NULL,
	event bigint NOT NULL,
	at timestamptz NOT NULL,
	PRIMARY KEY (factory, section)
) WITH (fillfactor = 70);
CREATE FUNCTION cloud.raises(of bigint, names text[], by bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
	PERFORM pg_advisory_xact_lock(hashtextextended('sections', of));
	INSERT INTO cloud.live_sections AS s SELECT of, n, 1, by, clock_timestamp() FROM (SELECT DISTINCT unnest(names) AS n) every
		ON CONFLICT (factory, section) DO UPDATE SET (version, event, at) = (s.version + 1, greatest(s.event, excluded.event), excluded.at);
END $$;
`}, {Lowest: 2, Rights: sectionRights, Tables: `
ALTER TABLE cloud.hosts ADD COLUMN gave boolean NOT NULL DEFAULT false, ADD COLUMN freed timestamptz NOT NULL DEFAULT 'epoch', ADD COLUMN despite boolean NOT NULL DEFAULT false;
`}, {Lowest: 46, Rights: sectionRights, Tables: `
LOCK TABLE cloud.factories IN ACCESS EXCLUSIVE MODE;
DROP TABLE cloud.forms, cloud.state_items, cloud.state_sets, cloud.state_acts, cloud.state_troubles, cloud.state_strays, cloud.state_rows, cloud.state_lines, cloud.states;
`}, {Lowest: 46, Rights: sectionRights, Tables: `
ALTER TABLE cloud.invitations ADD COLUMN state text NOT NULL DEFAULT '', ADD COLUMN secret text, ADD COLUMN key text UNIQUE, ADD COLUMN mail text, ADD COLUMN next timestamptz,
	ADD COLUMN unsure timestamptz, ADD COLUMN posted timestamptz, ADD COLUMN stood timestamptz, ADD COLUMN why text NOT NULL DEFAULT '';
CREATE INDEX ON cloud.invitations (factory) WHERE state = 'waits';
`}, {Lowest: 46, Rights: sessionRights, Tables: `
CREATE TABLE cloud.session_records (
	factory bigint NOT NULL REFERENCES cloud.factories,
	key bytea NOT NULL,
	unnamed boolean NOT NULL,
	started timestamptz NOT NULL,
	last timestamptz NOT NULL,
	until timestamptz NOT NULL,
	machine text NOT NULL,
	record json NOT NULL,
	PRIMARY KEY (factory, key)
);
CREATE INDEX ON cloud.session_records (factory, unnamed, started, key);
CREATE INDEX ON cloud.session_records (until);
`}}

type plain string

func (p plain) Error() string { return string(p) }

type caused struct {
	plain
	by error
}

func (c caused) Unwrap() error { return c.by }

func cause(err error) error {
	var refused *pgconn.PgError
	var said plain
	var own cloud.Own
	switch {
	case errors.As(err, &refused) && refused.Code[:2] == "28":
		return caused{plain("the database refuses the login (SQLSTATE " + refused.Code + ")"), err}
	case errors.As(err, &refused):
		return caused{plain(refused.Message + " (SQLSTATE " + refused.Code + ")"), err}
	case errors.As(err, &said):
		return said
	case errors.As(err, &own):
		return own
	case errors.Is(err, context.DeadlineExceeded):
		return caused{"the database took too long", err}
	}
	return caused{"the database does not answer", err}
}

func connect(ctx context.Context, address string, tracer pgx.QueryTracer, set ...func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		return nil, plain("it is not the address of a Postgres database")
	}
	config.ConnConfig.Tracer = tracer
	for _, one := range set {
		one(config)
	}
	return pgxpool.NewWithConfig(ctx, config)
}

func (v Versions) fits(at, lowest int) error {
	if at < len(v) {
		return cloud.Own(fmt.Sprintf("the schema cloud is at version %d, and this program needs %d, which satelle-server makes when it starts", at, len(v)))
	}
	if lowest > len(v) {
		return cloud.Own(fmt.Sprintf("the schema cloud is at version %d, which needs a program of version %d or later, and this program is of version %d", at, lowest, len(v)))
	}
	return nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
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
