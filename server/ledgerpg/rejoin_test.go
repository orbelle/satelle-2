package ledgerpg

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// A rollback of the hub is a command: Rejoin takes a database with item rows
// back to schema version 4, every head's state whole in hub_heads.state and
// verified by the load of the build before item rows (a strict decode and
// the seal at the head), with that build's trigger; a later start of a
// build with item rows moves the states into rows again.
func TestRejoinTakesTheLedgerBackForTheBuildBeforeItemRows(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	grant(t, f, "ada")
	for _, title := range []string{"one", "two"} {
		if _, err := f.NewStory("bob", factory.StoryFile{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	id := store.ID()
	before, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	c := context.Background()
	joined, err := Rejoin(c, u, t.Logf)
	if err != nil || !slices.Equal(joined, []string{id}) {
		t.Fatalf("rejoin joined %v: %v", joined, err)
	}
	var version, headerColumns int
	var items *string
	if err := db.pool.QueryRow(c, `SELECT (SELECT max(version) FROM ledger_migrations), to_regclass('hub_items')::text,
		(SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'hub_heads' AND column_name = 'header')`).
		Scan(&version, &items, &headerColumns); err != nil {
		t.Fatal(err)
	}
	if version != 4 || items != nil || headerColumns != 0 {
		t.Fatalf("after rejoin: schema %d, hub_items %v, header columns %d; want version 4 without them", version, items, headerColumns)
	}
	var head factory.Head
	var whole []byte
	if err := db.pool.QueryRow(c, `SELECT seq, hash, state FROM hub_heads WHERE factory = $1`, id).Scan(&head.Seq, &head.Hash, &whole); err != nil {
		t.Fatal(err)
	}
	st, err := decodeWhole(whole)
	if err != nil {
		t.Fatalf("the joined state does not decode strictly: %v", err)
	}
	if err := factory.CheckSealed(head, st); err != nil || st.Integrity != before.Integrity || len(st.Items) != len(before.Items) {
		t.Fatalf("the joined state does not verify as the state at the head: %v", err)
	}
	if err := exec(t, u, `UPDATE hub_heads SET state = state WHERE factory = $1`, id); err == nil || !strings.Contains(err.Error(), "only moves to a higher sequence") {
		t.Fatalf("the version 4 trigger was not restored: %v", err)
	}
	if again, err := Rejoin(c, u, t.Logf); err != nil || again != nil {
		t.Fatalf("a second rejoin at version 4 joined %v: %v", again, err)
	}
	restarted := openDB(t, u)
	if whole, rows := headLayout(t, restarted, id); whole != 0 || rows != len(before.Items) {
		t.Fatalf("the next start left %d bytes whole and %d item rows", whole, rows)
	}
	hosted := &factory.Factory{Dir: f.Dir, Store: factory.NewCachedLedger(restarted.Store(id))}
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "three"}); err != nil {
		t.Fatalf("a command after rejoin and a new start: %v", err)
	}
	if err := restarted.Store(id).verify(); err != nil {
		t.Fatal(err)
	}
}

// Rejoin refuses a state whose rows no longer match its seal, and changes
// nothing: the build before item rows would refuse it too.
func TestRejoinRefusesAnAlteredStateAndChangesNothing(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	one, err := f.NewStory("bob", factory.StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	tamperManifest(t, u, store.ID(), one.ID)
	if _, err := Rejoin(context.Background(), u, t.Logf); err == nil || !strings.Contains(err.Error(), one.ID) {
		t.Fatalf("rejoin of an altered state: %v", err)
	}
	var version int
	if err := db.pool.QueryRow(context.Background(), `SELECT max(version) FROM ledger_migrations`).Scan(&version); err != nil || version != SchemaVersion() {
		t.Fatalf("a refused rejoin left the schema at %d: %v", version, err)
	}
}

// The trigger rejoin restores is migration 1's, word for word.
func TestRejoinRestoresMigrationOnesTrigger(t *testing.T) {
	if !strings.Contains(migrations[0], strings.Replace(headsMoveV4, "CREATE OR REPLACE FUNCTION", "CREATE FUNCTION", 1)) {
		t.Fatal("headsMoveV4 is not migration 1's hub_heads_move")
	}
}
