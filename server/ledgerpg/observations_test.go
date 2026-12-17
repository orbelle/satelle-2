package ledgerpg

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2HubObservationsIsTheLogAppendOnlyByTrigger(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	f.Store = factory.NewCachedLedger(store)
	id := store.ID()
	for _, op := range []string{factory.OpWouldRefuse, factory.OpHookRun} {
		if ok, err := f.Observe(op, "sess-1", map[string]any{"harness": "claude", "rule": "r"}, false); err != nil || !ok {
			t.Fatalf("observe %s: %v %v", op, ok, err)
		}
	}
	c := context.Background()
	rows, err := db.pool.Query(c, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'hub_observations' ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := "factory,line,id,hash,prev,at,actor,host,session,operation,subject,epoch,evidence"
	if strings.Join(columns, ",") != want {
		t.Fatalf("hub_observations has columns %v, want %s", columns, want)
	}
	rows, err = db.pool.Query(c, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'hub_observations'::regclass AND contype IN ('p', 'u') ORDER BY conname`)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(keys, "; "); !strings.Contains(joined, "PRIMARY KEY (factory, line)") || !strings.Contains(joined, "UNIQUE (factory, id)") {
		t.Fatalf("hub_observations keys: %s", joined)
	}
	for _, stmt := range []string{
		`UPDATE hub_observations SET evidence = '{}' WHERE factory = $1`,
		`DELETE FROM hub_observations WHERE factory = $1`,
	} {
		if err := exec(t, u, stmt, id); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	lines, err := factory.ScanAll(store, factory.ObsMatch{})
	if err != nil || len(lines) != 2 || lines[1].Prev != lines[0].Hash {
		t.Fatalf("lines %+v %v", lines, err)
	}
	if err := exec(t, u, `INSERT INTO hub_observations (factory, line, id, hash, prev, at, actor, host, session, operation, subject, epoch, evidence)
		VALUES ($1, 3, $2, 'sha256:x', $3, 'now', 'satelle', 'h', 's', 'hook.run', 'x', 0, 'null')`, id, lines[0].ID, lines[1].Hash); err == nil {
		t.Fatal("a second line with one observation ID was stored")
	}
	if err := exec(t, u, `INSERT INTO hub_observations (factory, line, id, hash, prev, at, actor, host, session, operation, subject, epoch, evidence)
		VALUES ($1, 3, 'obs_gap', 'sha256:x', 'sha256:other', 'now', 'satelle', 'h', 's', 'hook.run', 'x', 0, 'null')`, id); err == nil || !strings.Contains(err.Error(), "does not continue") {
		t.Fatalf("a line that does not continue the log: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.VerifyObservations(); err != nil || n != 2 {
		t.Fatalf("verify: %d %v", n, err)
	}
	if chained := len(s.IndexByOperation(factory.OpWouldRefuse, factory.OpHookRun)); chained != 0 {
		t.Fatalf("%d hook observations reached the chain", chained)
	}
}

func TestAC2AnObservationAppendSendsNoNotice(t *testing.T) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	f.Store = factory.NewCachedLedger(store)
	id := store.ID()
	other := openDB(t, u)
	l := other.Listen()
	t.Cleanup(l.Close)
	listening(t, l)
	changed := l.Changed(id)
	if _, err := f.Observe(factory.OpHookRun, "sess-1", map[string]any{"harness": "claude"}, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		t.Fatal("an observation append woke the long polls")
	case <-time.After(time.Second):
	}
	grant(t, f, "ada")
	select {
	case <-changed:
	case <-time.After(30 * time.Second):
		t.Fatal("a commit sent no notice")
	}
}
