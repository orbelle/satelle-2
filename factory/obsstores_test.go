package factory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func sqliteDB(t *testing.T, f *Factory) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(f.Dir, LedgerDB))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestAC1SQLiteKeepsTheLogInAnAppendOnlyObservationsTable(t *testing.T) {
	f, id := appliedLedgerIn(t, "sqlite")
	f.Origin = Origin{Host: "nuc", Session: "sess-1"}
	for _, op := range []string{OpWouldRefuse, OpHookRun} {
		if _, err := f.Observe(op, id, map[string]any{"harness": "claude", "rule": "r"}, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(ObservationLogPath(f.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the SQLite store wrote a file log: %v", err)
	}
	db := sqliteDB(t, f)
	rows, err := db.Query("PRAGMA table_info(observations)")
	check(t, err)
	var columns []string
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var dflt any
		check(t, rows.Scan(&cid, &name, &kind, &notnull, &dflt, &pk))
		columns = append(columns, name)
	}
	rows.Close()
	for _, want := range []string{"line", "id", "hash", "prev", "at", "host", "session", "op", "subject", "epoch", "evidence"} {
		if !slices.Contains(columns, want) {
			t.Fatalf("observations has no column %s: %v", want, columns)
		}
	}
	lines := logLines(t, f)
	if len(lines) != 2 || lines[1].Prev != lines[0].Hash {
		t.Fatalf("lines: %+v", lines)
	}
	if _, err := db.Exec("UPDATE observations SET evidence = '{}' WHERE line = 1"); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("an update was not refused: %v", err)
	}
	if _, err := db.Exec("DELETE FROM observations WHERE line = 2"); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("a delete was not refused: %v", err)
	}
	_, err = db.Exec("INSERT INTO observations (line, id, hash, prev, at, actor, host, session, op, subject, epoch, evidence) VALUES (3, ?, 'sha256:x', ?, 'now', 'satelle', 'h', 's', 'hook.run', 'x', 0, 'null')",
		lines[0].ID, lines[1].Hash)
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("a second line with observation ID %s: %v", lines[0].ID, err)
	}
	if n, err := mustState(t, f).VerifyObservations(); err != nil || n != 2 {
		t.Fatalf("verify: %d %v", n, err)
	}
}

func TestAC1MigratingToSQLiteMovesTheFileLogIntoTheTable(t *testing.T) {
	f, id := anchoredLog(t, "file")
	if _, err := f.Observe(OpHookRun, id, map[string]any{"harness": "claude", "after": "anchor"}, false); err != nil {
		t.Fatal(err)
	}
	want := logRows(t, f)
	if _, err := MigrateToSQLite(f.Dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.observationLog().(*SQLiteStore); !ok {
		t.Fatalf("the log is in %T", f.observationLog())
	}
	got := logRows(t, f)
	if len(got) != len(want) {
		t.Fatalf("%d lines in the table, %d in the file", len(got), len(want))
	}
	for i := range want {
		if string(got[i]) != string(want[i]) {
			t.Fatalf("line %d:\n%s\n%s", i+1, got[i], want[i])
		}
	}
	if _, err := os.Stat(ObservationLogPath(f.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file log is still live: %v", err)
	}
	if _, err := os.Stat(ObservationLogPath(f.Dir) + ImportedLogSuffix); err != nil {
		t.Fatal(err)
	}
	if n, err := mustState(t, f).VerifyObservations(); err != nil || n != 7 {
		t.Fatalf("verify after the move: %d %v", n, err)
	}
}

func TestAC1ALayoutOneLedgerTakesItsFileLogIntoTheTableOnOpen(t *testing.T) {
	f, _ := anchoredLog(t, "sqlite")
	want := logRows(t, f)
	db := sqliteDB(t, f)
	for _, stmt := range []string{"DROP TABLE observations", "PRAGMA user_version = 1"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	var file []byte
	for _, row := range want {
		file = append(append(file, row...), '\n')
	}
	check(t, os.MkdirAll(filepath.Dir(ObservationLogPath(f.Dir)), 0o700))
	check(t, os.WriteFile(ObservationLogPath(f.Dir), file, 0o600))
	s, err := OpenSQLite(f.Dir)
	check(t, err)
	defer s.Close()
	got, err := ScanAll(s, ObsMatch{})
	check(t, err)
	if len(got) != len(want) || got[len(got)-1].Hash != lineHash(want[len(want)-1]) {
		t.Fatalf("%d lines after the upgrade, want %d", len(got), len(want))
	}
	if layout, err := tableLayout(s.db); err != nil || layout != sqliteLayout {
		t.Fatalf("layout %d %v", layout, err)
	}
	if _, err := os.Stat(ObservationLogPath(f.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file log is still live: %v", err)
	}
}

func TestAC1ASecondOpenerOfALayoutOneLedgerFindsTheLogTakenBeforeItIsSetAside(t *testing.T) {
	f, _ := anchoredLog(t, "sqlite")
	want := logRows(t, f)
	db := sqliteDB(t, f)
	for _, stmt := range []string{"DROP TABLE observations", "PRAGMA user_version = 1"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	var file []byte
	for _, row := range want {
		file = append(append(file, row...), '\n')
	}
	check(t, os.MkdirAll(filepath.Dir(ObservationLogPath(f.Dir)), 0o700))
	check(t, os.WriteFile(ObservationLogPath(f.Dir), file, 0o600))
	opener := func() *SQLiteStore {
		t.Helper()
		db, err := sql.Open("sqlite", SQLiteDSN(filepath.Join(f.Dir, LedgerDB), true))
		check(t, err)
		t.Cleanup(func() { db.Close() })
		return &SQLiteStore{Dir: f.Dir, db: db}
	}
	first, second := opener(), opener()
	if layout, err := tableLayout(second.db); err != nil || layout != 1 {
		t.Fatalf("the second opener reads layout %d %v before the first upgrades", layout, err)
	}
	if imported, err := first.upgrade(); err != nil || !imported {
		t.Fatalf("the first opener: imported %v, %v", imported, err)
	}
	if imported, err := second.upgrade(); err != nil || imported {
		t.Fatalf("the second opener, before the file log is set aside: imported %v, %v", imported, err)
	}
	check(t, setFileLogAside(f.Dir))
	got, err := ScanAll(first, ObsMatch{})
	check(t, err)
	if len(got) != len(want) || got[len(got)-1].Hash != lineHash(want[len(want)-1]) {
		t.Fatalf("%d lines after both upgrades, want %d", len(got), len(want))
	}
}

func TestAC3AnchorsCarryTheRunningTotalPerOperation(t *testing.T) {
	eachLogStore(t, func(t *testing.T, store string) {
		f, id := appliedLedgerIn(t, store)
		clock := &stepClock{now: time.Now().UTC()}
		f.EventClock = clock.Now
		observe := func(op string, n int) {
			t.Helper()
			for range n {
				if _, err := f.Observe(op, id, map[string]any{"harness": "claude"}, false); err != nil {
					t.Fatal(err)
				}
			}
		}
		story := func(title string) {
			t.Helper()
			if _, err := raiseConfirmed(f, "bob", StoryFile{Title: title}); err != nil {
				t.Fatal(err)
			}
		}
		observe(OpHookRun, 2)
		observe(OpWouldRefuse, 1)
		story("a")
		clock.Add(16 * time.Minute)
		observe(OpHookRun, 3)
		story("b")
		a := anchors(t, mustState(t, f))
		if len(a) != 2 {
			t.Fatalf("anchors: %+v", a)
		}
		if a[0].Totals[OpHookRun] != 2 || a[0].Totals[OpWouldRefuse] != 1 {
			t.Fatalf("first anchor totals: %+v", a[0])
		}
		if a[1].Line != 6 || a[1].Hash != logLines(t, f)[5].Hash || a[1].Counts[OpHookRun] != 3 || a[1].Counts[OpWouldRefuse] != 0 ||
			a[1].Totals[OpHookRun] != 5 || a[1].Totals[OpWouldRefuse] != 1 {
			t.Fatalf("second anchor: %+v", a[1])
		}
	})
}

func TestAC8AnAnchorAfterOneWithoutTotalsCountsFromTheFirstLine(t *testing.T) {
	f, id := appliedLedgerIn(t, "file")
	clock := &stepClock{now: time.Now().UTC()}
	f.EventClock = clock.Now
	for range 4 {
		if _, err := f.Observe(OpSessionSeen, id, map[string]any{"harness": "claude"}, false); err != nil {
			t.Fatal(err)
		}
	}
	lines := logLines(t, f)
	check(t, f.update(func(s *State) error {
		s.leaveObservationsUnanchored()
		s.record("satelle", OpObserveAnchor, s.HubID, "", mustJSON(map[string]any{
			"line": 4, "hash": lines[3].Hash, "from": 0, "counts": map[string]int{OpSessionSeen: 4}}))
		return nil
	}))
	if _, err := f.Observe(OpSessionSeen, id, map[string]any{"harness": "claude"}, false); err != nil {
		t.Fatal(err)
	}
	clock.Add(16 * time.Minute)
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "anchor"}); err != nil {
		t.Fatal(err)
	}
	a := anchors(t, mustState(t, f))
	if len(a) != 2 || a[1].From != 4 || a[1].Counts[OpSessionSeen] != 1 || a[1].Totals[OpSessionSeen] != 5 {
		t.Fatalf("anchors: %+v", a)
	}
}

func TestAC3AReplicaCountsSessionsFromTheChainAndTheLatestAnchor(t *testing.T) {
	f, _ := appliedLedgerIn(t, "file")
	clock := &stepClock{now: time.Now().UTC()}
	f.EventClock = clock.Now
	check(t, f.update(func(s *State) error {
		s.record("satelle", OpSessionSeen, "old-1", "", `{"harness":"claude"}`)
		return nil
	}))
	seen := func(session string) {
		t.Helper()
		f.Origin.Session = session
		if _, err := f.Observe(OpSessionSeen, session, map[string]any{"harness": "claude"}, true); err != nil {
			t.Fatal(err)
		}
	}
	seen("new-1")
	seen("new-2")
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "anchors"}); err != nil {
		t.Fatal(err)
	}
	hub := mustState(t, f)
	atAnchor, err := hub.SessionsRecorded()
	check(t, err)
	replica := Reduce(hub)
	if replica.HoldsObservationLog() {
		t.Fatal("a replica holds the log")
	}
	if got, err := replica.SessionsRecorded(); err != nil || got != atAnchor || got != 3 {
		t.Fatalf("replica %d %v, hub at the anchor %d, want 3", got, err, atAnchor)
	}
	seen("new-3")
	hub = mustState(t, f)
	if n, _ := hub.SessionsRecorded(); n != 4 {
		t.Fatalf("hub host %d sessions, want 4", n)
	}
	if n, _ := Reduce(hub).SessionsRecorded(); n != 3 {
		t.Fatalf("replica %d sessions before the next anchor, want 3 (the count at the latest anchor)", n)
	}
	clock.Add(16 * time.Minute)
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "next anchor"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := Reduce(mustState(t, f)).SessionsRecorded(); n != 4 {
		t.Fatalf("replica %d sessions after the next anchor, want 4", n)
	}
}

func leasedLedger(t *testing.T, store string) (*Factory, string) {
	t.Helper()
	f := ownedLedger(t)
	if store == "sqlite" {
		if _, err := MigrateToSQLite(f.Dir); err != nil {
			t.Fatal(err)
		}
	}
	check(t, f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}))
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", source(process(flow), revA, nil)); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "leased"})
	check(t, err)
	if _, err := f.Claim("claude", Claim{Item: r.ID}); err != nil {
		t.Fatal(err)
	}
	return f, r.ID
}

func TestAC4ALateRefusedUnderALeaseIsARefusedEventOnItsItem(t *testing.T) {
	eachLogStore(t, func(t *testing.T, store string) {
		f, id := leasedLedger(t, store)
		f.Origin = Origin{Host: "laptop", Session: "remote-1"}
		at := time.Now().UTC()
		refused := Observation{ID: "OBSR", Op: OpRefused, Item: "remote-1", LeaseItem: id, Epoch: 1, At: at,
			Evidence: json.RawMessage(`{"harness":"claude","rule":"outside-scope"}`)}
		for range 2 {
			check(t, f.RecordLate("claude", refused))
		}
		trip := Observation{ID: "OBST", Op: OpTripwire, Item: id, LeaseItem: id, Epoch: 1, At: at, Evidence: json.RawMessage(`{"harness":"claude","path":"x"}`)}
		check(t, f.RecordLate("claude", trip))
		unbound := Observation{ID: "OBSU", Op: OpRefused, Item: "remote-2", At: at, Evidence: json.RawMessage(`{"harness":"claude","rule":"unbound"}`)}
		check(t, f.RecordLate("claude", unbound))
		check(t, f.Release("claude", id, 1))
		fenced := refused
		fenced.ID = "OBSF"
		check(t, f.RecordLate("claude", fenced))
		s := mustState(t, f)
		chain := chainOps(s, OpRefused)
		if len(chain) != 2 {
			t.Fatalf("refused in the chain: %+v", chain)
		}
		for i, wantStale := range []bool{false, true} {
			var d map[string]any
			check(t, json.Unmarshal([]byte(chain[i].Evidence), &d))
			if chain[i].Subject != id || chain[i].Epoch != 1 || d["late"] != true || d["stale"] != wantStale || d["rule"] != "outside-scope" {
				t.Fatalf("refused %d: %+v %v", i, chain[i], d)
			}
		}
		lines := logLines(t, f)
		if len(lines) != 2 || lines[0].Op != OpTripwire || lines[1].Op != OpRefused || lines[1].Subject != "remote-2" {
			t.Fatalf("log: %+v", lines)
		}
	})
}
