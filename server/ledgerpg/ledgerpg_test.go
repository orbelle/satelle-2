package ledgerpg

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
)

// AC8: the Postgres tests run against SATELLE_TEST_POSTGRES_URL or a
// throwaway postgres:17-alpine container (internal/pgtest), each in its own
// schema, and never skip.
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

// openDB opens the ledger database at u, closed before u's schema is
// dropped.
func openDB(t *testing.T, u string) *DB {
	t.Helper()
	db, err := Open(context.Background(), u, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	db.SetAudit(1) // tests audit every commit
	t.Cleanup(db.Close)
	return db
}

// newDB is a ledger database in a fresh schema, and the schema's URL.
func newDB(t *testing.T) (*DB, string) {
	t.Helper()
	u := pgtest.Schema(t)
	return openDB(t, u), u
}

// exec runs sql on its own connection to u, as a person with psql would.
func exec(t *testing.T, u, sql string, args ...any) error {
	t.Helper()
	c := context.Background()
	conn, err := pgx.Connect(c, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(c)
	_, err = conn.Exec(c, sql, args...)
	return err
}

// tamper runs stmts ($1 is the factory id) with the append-only triggers
// disabled, as someone with the table owner's rights could: an alteration
// "by other means".
func tamper(t *testing.T, u, id string, stmts ...string) {
	t.Helper()
	c := context.Background()
	conn, err := pgx.Connect(c, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(c)
	tx, err := conn.Begin(c)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(c)
	run := func(sql string, args ...any) {
		if _, err := tx.Exec(c, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`ALTER TABLE hub_events DISABLE TRIGGER USER`)
	run(`ALTER TABLE hub_heads DISABLE TRIGGER USER`)
	for _, sql := range stmts {
		run(sql, id)
	}
	run(`ALTER TABLE hub_events ENABLE TRIGGER USER`)
	run(`ALTER TABLE hub_heads ENABLE TRIGGER USER`)
	if err := tx.Commit(c); err != nil {
		t.Fatal(err)
	}
}

// tamperEvent appends to the evidence of event seq.
func tamperEvent(t *testing.T, u, id string, seq uint64) {
	t.Helper()
	tamper(t, u, id, fmt.Sprintf(`UPDATE hub_events SET event = convert_to(jsonb_set(convert_from(event, 'UTF8')::jsonb, '{Evidence}',
		to_jsonb(convert_from(event, 'UTF8')::jsonb->>'Evidence' || ' (changed)'))::text, 'UTF8')
		WHERE factory = $1 AND seq = %d`, seq))
}

// tamperState grants mallory bob's roles in the head row's header.
func tamperState(t *testing.T, u, id string) {
	t.Helper()
	tamper(t, u, id, `UPDATE hub_heads SET header = convert_to(jsonb_set(convert_from(header, 'UTF8')::jsonb, '{Authority,mallory}',
		convert_from(header, 'UTF8')::jsonb->'Authority'->'bob')::text, 'UTF8') WHERE factory = $1`)
}

// tamperManifest changes item's digest, its manifest entry, in its row.
func tamperManifest(t *testing.T, u, id, item string) {
	t.Helper()
	tamper(t, u, id, fmt.Sprintf(`UPDATE hub_items SET digest = '%s' WHERE factory = $1 AND item = '%s'`, storetest.OtherDigest, item))
}

// headBack moves the head row back one event, keeping its state.
const headBack = `UPDATE hub_heads SET seq = seq - 1,
	hash = (SELECT hash FROM hub_events e WHERE e.factory = $1 AND e.seq = hub_heads.seq - 1) WHERE factory = $1`

var kernelDeveloper = kernel.Principal{Roles: []string{"developer"}}

// schemaURL maps a store to the URL of its schema, for the tamper hooks.
var schemaURL sync.Map

// PG is the harness of the Postgres store: each store in a fresh schema.
var PG = storetest.Harness{
	Name: "postgres",
	New: func(t *testing.T) factory.LedgerStore {
		db, u := newDB(t)
		s := db.Store("")
		schemaURL.Store(s, u)
		return s
	},
	TamperEvent: func(t *testing.T, store factory.LedgerStore, seq uint64) {
		u, _ := schemaURL.Load(store)
		tamperEvent(t, u.(string), store.(*Store).ID(), seq)
	},
	TamperState: func(t *testing.T, store factory.LedgerStore) {
		u, _ := schemaURL.Load(store)
		tamperState(t, u.(string), store.(*Store).ID())
	},
	TamperManifest: func(t *testing.T, store factory.LedgerStore, item string) {
		u, _ := schemaURL.Load(store)
		tamperManifest(t, u.(string), store.(*Store).ID(), item)
	},
	Cached: true,
}

// AC1: the Postgres store passes the store contract of story 17 (append
// after head, stale heads refused, one of two concurrent committers wins,
// the chain and the seal verified on load, the bounded retry).
func TestPostgresStoreContract(t *testing.T) { storetest.Contract(t, PG) }

// AC1: one command sequence against the file store and the Postgres store,
// its cache dropped before every command, commits byte-identical sealed
// states and chains.
func TestParityFileAndPostgres(t *testing.T) { storetest.Parity(t, storetest.File, PG) }

func TestAC5SeedRendersFromPostgres(t *testing.T) { storetest.Seed(t, PG) }

// AC1: the migrations create the four tables with their keys, and record
// their version; a second open applies nothing.
func TestMigrationsCreateTheLedgerTables(t *testing.T) {
	db, u := newDB(t)
	c := context.Background()
	columns := map[string][]string{
		"hub_factories": {"factory", "name", "schema", "created", "archived", "verified_seq", "verified_hash"},
		"hub_heads":     {"factory", "seq", "hash", "state", "header"},
		"hub_items":     {"factory", "item", "body", "digest", "stub"},
		"hub_events":    {"factory", "seq", "hash", "prev_hash", "at", "actor", "actor_kind", "session", "host", "operation", "item", "event"},
		"hub_blobs":     {"factory", "sha256", "size", "stored"},
	}
	for table, want := range columns {
		rows, err := db.pool.Query(c, `SELECT column_name FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("AC1: %s has columns %v, want %v", table, got, want)
		}
	}
	rows, err := db.pool.Query(c, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'hub_events'::regclass AND contype IN ('p', 'u') ORDER BY conname`)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(keys, "; ")
	for _, want := range []string{"PRIMARY KEY (factory, seq)", "UNIQUE (factory, prev_hash)", "UNIQUE (factory, hash)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("AC1: hub_events lacks %s: %s", want, joined)
		}
	}
	var version int
	if err := db.pool.QueryRow(c, `SELECT max(version) FROM ledger_migrations`).Scan(&version); err != nil || version != SchemaVersion() {
		t.Fatalf("AC1: ledger_migrations at %d: %v", version, err)
	}
	var logs []string
	again, err := Open(c, u, func(format string, args ...any) { logs = append(logs, format) })
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if len(logs) != 1 || !strings.Contains(logs[0], "schema at version") {
		t.Fatalf("AC1: a second open migrated again: %v", logs)
	}
}

// initFactory makes a factory in db and returns its store and factory.
func initFactory(t *testing.T, db *DB) (*Store, *factory.Factory) {
	t.Helper()
	store := db.Store("")
	f, err := factory.InitOwnedIn(store, "app", storetest.Owner)
	if err != nil {
		t.Fatal(err)
	}
	f.Dir = t.TempDir()
	return store, f
}

func grant(t *testing.T, f *factory.Factory, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := f.AddPrincipal("bob", name, kernelDeveloper); err != nil {
			t.Fatal(err)
		}
	}
}

// AC4: the database refuses an UPDATE or DELETE on hub_events, and any
// change of hub_heads but a move to a higher sequence whose event exists.
func TestRecordIsAppendOnly(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada", "cy")
	id := store.ID()
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"update an event":            `UPDATE hub_events SET actor = 'mallory' WHERE factory = $1 AND seq = 2`,
		"delete an event":            `DELETE FROM hub_events WHERE factory = $1 AND seq = (SELECT max(seq) FROM hub_events WHERE factory = $1)`,
		"truncate the events":        `TRUNCATE hub_events CASCADE`,
		"move the head back":         `UPDATE hub_heads SET seq = seq - 1, hash = (SELECT hash FROM hub_events e WHERE e.factory = $1 AND e.seq = hub_heads.seq - 1) WHERE factory = $1`,
		"rewrite the state in place": `UPDATE hub_heads SET state = state || '\x20'::bytea WHERE factory = $1`,
		"head beyond the events":     `UPDATE hub_heads SET seq = seq + 1, hash = 'sha256:none' WHERE factory = $1`,
		"delete the head":            `DELETE FROM hub_heads WHERE factory = $1`,
		"append off the chain":       `INSERT INTO hub_events (factory, seq, hash, prev_hash, at, actor, actor_kind, session, host, operation, item, event) VALUES ($1, 99, 'sha256:x', 'sha256:y', '', 'm', 'person', '', '', 'x', '', '\x7b7d')`,
	} {
		if strings.Contains(sql, "TRUNCATE") {
			if err := exec(t, u, sql); err == nil {
				t.Errorf("AC4: %s was allowed", name)
			}
			continue
		}
		if err := exec(t, u, sql, id); err == nil {
			t.Errorf("AC4: %s was allowed", name)
		}
	}
	if now, _, err := store.LoadHead(); err != nil || now != head {
		t.Fatalf("AC4: the head moved: %+v %v", now, err)
	}
	if _, err := factory.Load(store); err != nil {
		t.Fatalf("AC4: the ledger no longer loads: %v", err)
	}
	// A head move to a higher sequence whose event exists is allowed: a
	// command still commits.
	grant(t, f, "dee")
}

// AC4: a chain altered by other means, or a state whose seal or head
// binding fails, makes the factory refuse writes when a process loads it,
// saying to run satelle doctor --fix.
func TestAlteredLedgerRefusesWritesOnLoad(t *testing.T) {
	for name, alter := range map[string]func(t *testing.T, u, id string){
		"changed event":                   func(t *testing.T, u, id string) { tamperEvent(t, u, id, 2) },
		"changed state":                   tamperState,
		"head row not bound to its state": func(t *testing.T, u, id string) { tamper(t, u, id, headBack) },
		"event removed at the head": func(t *testing.T, u, id string) {
			tamper(t, u, id, headBack, `DELETE FROM hub_events WHERE factory = $1 AND seq = (SELECT max(seq) FROM hub_events WHERE factory = $1)`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, u := newDB(t)
			store, f := initFactory(t, db)
			grant(t, f, "ada", "cy")
			if _, err := factory.Load(factory.NewCachedLedger(store)); err != nil {
				t.Fatal(err)
			}
			id := store.ID()
			alter(t, u, id)
			// A restarted process loads the factory.
			restarted := &factory.Factory{Store: factory.NewCachedLedger(openDB(t, u).Store(id)), Dir: t.TempDir()}
			_, err := restarted.Snapshot()
			if err == nil || !strings.Contains(err.Error(), "refuses writes") || !strings.Contains(err.Error(), "satelle doctor --fix") {
				t.Fatalf("AC4: a %s loaded: %v", name, err)
			}
			if err := restarted.AddPrincipal("bob", "eve", kernelDeveloper); err == nil || !strings.Contains(err.Error(), "satelle doctor --fix") {
				t.Fatalf("AC4: a write onto a %s: %v", name, err)
			}
		})
	}
}

// AC5: a restarted process loads the head row and every event into a full
// State, verifies the chain from the last verified sequence and the seal,
// and records the head as verified; before each command it reads only the
// events after its cached head, so a command never runs without its
// events.
func TestRestartLoadsAndCatchesUp(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada", "cy")
	id := store.ID()

	reads := &counting{LedgerStore: openDB(t, u).Store(id)}
	cached := factory.NewCachedLedger(reads)
	restarted := &factory.Factory{Store: cached, Dir: t.TempDir()}
	s, err := restarted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if uint64(len(s.Events)) != s.Sequence || s.Sequence == 0 {
		t.Fatalf("AC5: loaded %d events at sequence %d", len(s.Events), s.Sequence)
	}
	var seq uint64
	var hash string
	if err := db.pool.QueryRow(context.Background(), `SELECT verified_seq, verified_hash FROM hub_factories WHERE factory = $1`, id).Scan(&seq, &hash); err != nil {
		t.Fatal(err)
	}
	if seq != s.Sequence || hash != s.Events[len(s.Events)-1].Hash {
		t.Fatalf("AC5: verified %d %s, head %d", seq, hash, s.Sequence)
	}

	// Another machine moves the head; the restarted process catches up
	// with only the events after its cached head, and its command runs on
	// the whole chain.
	grant(t, f, "dee")
	restarted.Guard = func(s *factory.State) error {
		if uint64(len(s.Events)) != s.Sequence {
			t.Errorf("AC5: a transaction ran on %d events at sequence %d", len(s.Events), s.Sequence)
		}
		return nil
	}
	full := reads.full
	grant(t, restarted, "eve")
	if reads.full != full || reads.after == 0 {
		t.Fatalf("AC5: catch-up read the whole chain %d more times, after the head %d times", reads.full-full, reads.after)
	}
	got, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ada", "cy", "dee", "eve"} {
		if _, ok := got.Authority[name]; !ok {
			t.Fatalf("AC5: %s missing", name)
		}
	}
}

// counting counts the reads of a store from the start and after a head.
type counting struct {
	factory.LedgerStore
	full, after int
}

func (c *counting) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	if after == 0 {
		c.full++
	} else {
		c.after++
	}
	return c.LedgerStore.ReadEvents(after, limit)
}

// AC7: no error carries the URL's password.
func TestErrorsCarryNoPassword(t *testing.T) {
	const password = "Very-s3cret-ledger-pa55"
	for _, u := range []string{
		"postgres://satelle:" + password + "@127.0.0.1:1/satelle?connect_timeout=2",
		"postgres://satelle:" + password + "@[::1",
	} {
		_, err := Open(context.Background(), u, nil)
		if err == nil || strings.Contains(err.Error(), password) {
			t.Fatalf("AC7: %v", err)
		}
	}
}

// The head row holds the sealed state's header, without events, items or
// manifest, and hub_items each item with its manifest entry: together the
// sealed state state.json holds beside the events.
func TestHeadRowHoldsTheSealedState(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada")
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	var whole, raw []byte
	if err := db.pool.QueryRow(context.Background(), `SELECT state, header FROM hub_heads WHERE factory = $1`, store.ID()).Scan(&whole, &raw); err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if len(whole) != 0 || s["Events"] != nil || s["Integrity"] == "" || s["Manifest"] != nil || len(s["Items"].(map[string]any)) != 0 {
		t.Fatalf("head row: whole state %d bytes, events %v, integrity %v, manifest %v, items %v", len(whole), s["Events"], s["Integrity"], s["Manifest"], s["Items"])
	}
	sealed, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.pool.Query(context.Background(), `SELECT item, digest, stub FROM hub_items WHERE factory = $1`, store.ID())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var id, digest, stub string
		if err := rows.Scan(&id, &digest, &stub); err != nil {
			t.Fatal(err)
		}
		if e := sealed.Manifest[id]; e.Item != digest || e.Stub != stub {
			t.Errorf("item %s's row carries %s %s, its manifest entry %+v", id, digest, stub, e)
		}
		n++
	}
	if n != len(sealed.Items) || n == 0 {
		t.Fatalf("hub_items holds %d rows for %d items", n, len(sealed.Items))
	}
}

// AC3, AC5: a restarted process verifying the head row refuses a seal 2
// state whose manifest was extended, dropped or given an unknown seal
// outside Satelle, before LoadHead returns it, and never records that head
// as verified.
func TestFirstLoadRefusesAChangedManifest(t *testing.T) {
	for name, sql := range map[string]string{
		"manifest entry added":   `INSERT INTO hub_items (factory, item, body, digest, stub) VALUES ($1, 'sto_zzz', '{"ID":"sto_zzz"}', 'x', 'y')`,
		"manifest entry dropped": `DELETE FROM hub_items WHERE factory = $1 AND item = (SELECT min(item) FROM hub_items WHERE factory = $1)`,
		"unknown seal": `UPDATE hub_heads SET header = convert_to(jsonb_set(convert_from(header, 'UTF8')::jsonb, '{Seal}',
			'7'::jsonb)::text, 'UTF8') WHERE factory = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			db, u := newDB(t)
			store, f := initFactory(t, db)
			grant(t, f, "ada")
			if _, err := f.NewStory("bob", factory.StoryFile{Title: "one"}); err != nil {
				t.Fatal(err)
			}
			id := store.ID()
			var verified uint64
			if err := db.pool.QueryRow(context.Background(), `SELECT verified_seq FROM hub_factories WHERE factory = $1`, id).Scan(&verified); err != nil {
				t.Fatal(err)
			}
			tamper(t, u, id, sql)
			restarted := openDB(t, u)
			if _, _, err := restarted.Store(id).LoadHead(); err == nil || !strings.Contains(err.Error(), "satelle doctor --fix") {
				t.Fatalf("a %s loaded: %v", name, err)
			}
			var after uint64
			if err := restarted.pool.QueryRow(context.Background(), `SELECT verified_seq FROM hub_factories WHERE factory = $1`, id).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != verified {
				t.Fatalf("a %s was recorded as verified: %d, before %d", name, after, verified)
			}
		})
	}
}
