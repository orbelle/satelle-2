package factory

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

var logStores = []string{"file", "sqlite"}

func eachLogStore(t *testing.T, fn func(t *testing.T, store string)) {
	for _, store := range logStores {
		t.Run(store, func(t *testing.T) { fn(t, store) })
	}
}

func appliedLedger(t *testing.T) (*Factory, string) {
	t.Helper()
	return appliedLedgerIn(t, "file")
}

func appliedLedgerIn(t *testing.T, store string) (*Factory, string) {
	t.Helper()
	f := ownedLedger(t)
	if store == "sqlite" {
		if _, err := MigrateToSQLite(f.Dir); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.ledger().(*SQLiteStore); !ok {
			t.Fatalf("the ledger is in %T", f.ledger())
		}
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "s"})
	if err != nil {
		t.Fatal(err)
	}
	return f, r.ID
}

func sealedNow(t *testing.T, f *Factory) string {
	t.Helper()
	head, s, err := f.ledger().LoadHead()
	check(t, err)
	b, err := json.Marshal(s)
	check(t, err)
	return fmt.Sprintf("%d %s %s", head.Seq, head.Hash, b)
}

func logRows(t *testing.T, f *Factory) [][]byte {
	t.Helper()
	raws, _, err := rawLinesOf(f.observationLog())
	check(t, err)
	return raws
}

func logLines(t *testing.T, f *Factory) []ObsLine {
	t.Helper()
	lines, err := mustState(t, f).ObservationLines()
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

func chainOps(s *State, op string) []Event {
	var out []Event
	for _, e := range s.Events {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// AC1: each hook observation recorded through Observe is one JSON line in
// runtime/observations/log.jsonl, carrying its ID, time, host, session,
// operation, subject, epoch, evidence and the previous line's hash; the
// ledger head and state.json's bytes do not change.
func TestHookObservationsGoToTheLogNotTheChain(t *testing.T) {
	eachLogStore(t, testHookObservationsGoToTheLogNotTheChain)
}

func testHookObservationsGoToTheLogNotTheChain(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	f.Origin = Origin{Host: "nuc", Session: "sess-1"}
	before := sealedNow(t, f)
	head := HeadOf(mustState(t, f).Events)
	cases := []struct {
		op, subject string
		evidence    map[string]any
	}{
		{OpWouldRefuse, id, map[string]any{"harness": "claude", "rule": "protected-path", "epoch": 4}},
		{OpHookRun, id, map[string]any{"harness": "claude", "checks": []string{"outside-checkout"}}},
		{OpTripwire, id, map[string]any{"harness": "claude", "path": "x", "epoch": 4}},
		{OpSessionSeen, "sess-1", map[string]any{"harness": "claude"}},
		{OpHookGap, "hook", map[string]any{"harness": "claude", "what": "crash"}},
	}
	for _, c := range cases {
		if ok, err := f.Observe(c.op, c.subject, c.evidence, c.op == OpSessionSeen); err != nil || !ok {
			t.Fatalf("%s: %v %v", c.op, ok, err)
		}
	}
	if sealedNow(t, f) != before || HeadOf(mustState(t, f).Events) != head {
		t.Fatal("a hook observation changed the sealed state or the ledger head")
	}
	rows := logRows(t, f)
	if len(rows) != len(cases) {
		t.Fatalf("%d lines, want %d:\n%s", len(rows), len(cases), bytes.Join(rows, []byte("\n")))
	}
	prev := ""
	for i, row := range rows {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(row), &m); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"n", "id", "at", "actor", "host", "session", "op", "subject", "epoch", "evidence", "prev"} {
			if _, ok := m[key]; !ok {
				t.Fatalf("line %d has no %q: %s", i+1, key, row)
			}
		}
		var o ObsLine
		check(t, json.Unmarshal([]byte(row), &o))
		if o.N != uint64(i+1) || o.Prev != prev || o.ID == "" || o.Op != cases[i].op || o.Subject != cases[i].subject ||
			o.Host != "nuc" || o.Session != "sess-1" || o.Actor != "satelle" {
			t.Fatalf("line %d: %+v", i+1, o)
		}
		if _, err := time.Parse(time.RFC3339Nano, o.At); err != nil {
			t.Fatalf("line %d time: %v", i+1, err)
		}
		prev = lineHash([]byte(row))
	}
	var first ObsLine
	check(t, json.Unmarshal([]byte(rows[0]), &first))
	if first.Epoch != 4 || !strings.Contains(string(first.Evidence), `"rule":"protected-path"`) {
		t.Fatalf("epoch and evidence: %+v", first)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// AC2: an enforce refusal on a bound item stays in the chain on that item;
// one from a session no lease binds goes to the log. A would_refuse from
// satelle commit or a gate (no harness in its evidence) is appended to the
// chain as before.
func TestRefusedOnAnItemAndCommitRefusalsStayInTheChain(t *testing.T) {
	eachLogStore(t, testRefusedOnAnItemAndCommitRefusalsStayInTheChain)
}

func testRefusedOnAnItemAndCommitRefusalsStayInTheChain(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	if _, err := f.Observe(OpRefused, id, map[string]any{"harness": "claude", "rule": "outside-scope"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Observe(OpRefused, "sess-unbound", map[string]any{"harness": "claude", "rule": "unbound"}, false); err != nil {
		t.Fatal(err)
	}
	commit := map[string]any{"command": "commit", "rule": "outside-scope", "epoch": 2}
	if _, err := f.Observe(OpWouldRefuse, id, commit, false); err != nil {
		t.Fatal(err)
	}
	gate := map[string]any{"gate": "scope", "result": "reject"}
	if _, err := f.Observe(OpWouldRefuse, id, gate, false); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	refused := chainOps(s, OpRefused)
	if len(refused) != 1 || refused[0].Subject != id || refused[0].Actor != "satelle" {
		t.Fatalf("refused in the chain: %+v", refused)
	}
	wr := chainOps(s, OpWouldRefuse)
	if len(wr) != 2 || !strings.Contains(wr[0].Evidence, `"command":"commit"`) || !strings.Contains(wr[1].Evidence, `"gate":"scope"`) {
		t.Fatalf("commit and gate would_refuse in the chain: %+v", wr)
	}
	lines := logLines(t, f)
	if len(lines) != 1 || lines[0].Op != OpRefused || lines[0].Subject != "sess-unbound" {
		t.Fatalf("log: %+v", lines)
	}
}

// AC3: an observation a replica's outbox sends (the hub command observe) is
// appended to the log with late, stale, observed_at and observation_id, and
// a retry of the same observation ID is recorded once. One that is not a
// hook observation (satelle commit's would_refuse) stays in the chain.
func TestLateObservationsGoToTheLogOnce(t *testing.T) {
	eachLogStore(t, testLateObservationsGoToTheLogOnce)
}

func testLateObservationsGoToTheLogOnce(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	f.Origin = Origin{Host: "laptop", Session: "remote-1"}
	before := sealedNow(t, f)
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	o := Observation{ID: "OBSA", Op: OpTripwire, Item: id, Epoch: 3, At: at, Evidence: json.RawMessage(`{"harness":"claude","path":"x"}`)}
	for range 2 {
		check(t, f.RecordLate("bob", o))
	}
	seen := Observation{ID: "OBSB", Op: OpSessionSeen, Item: "remote-1", At: at, Evidence: json.RawMessage(`{"harness":"claude"}`)}
	check(t, f.RecordLate("bob", seen))
	seen.ID = "OBSC" // the same session's end reported again
	check(t, f.RecordLate("bob", seen))
	if sealedNow(t, f) != before {
		t.Fatal("a late hook observation rewrote the ledger")
	}
	lines := logLines(t, f)
	if len(lines) != 2 {
		t.Fatalf("want the tripwire and one session.seen, got %+v", lines)
	}
	l := lines[0]
	var d map[string]any
	check(t, json.Unmarshal(l.Evidence, &d))
	if l.ID != "OBSA" || l.Actor != "bob" || l.Epoch != 3 || l.Session != "remote-1" || d["late"] != true || d["stale"] != true ||
		d["observation_id"] != "OBSA" || d["observed_at"] != at.Format(time.RFC3339) || d["path"] != "x" {
		t.Fatalf("late line: %+v %v", l, d)
	}
	commit := Observation{ID: "OBSD", Op: OpWouldRefuse, Item: id, At: at, Evidence: json.RawMessage(`{"command":"commit","rule":"outside-scope"}`)}
	for range 2 {
		check(t, f.RecordLate("bob", commit))
	}
	wr := chainOps(mustState(t, f), OpWouldRefuse)
	if len(wr) != 1 || !strings.Contains(wr[0].Evidence, `"late":true`) || !strings.Contains(wr[0].Evidence, `"observation_id":"OBSD"`) {
		t.Fatalf("commit would_refuse in the chain once: %+v", wr)
	}
	if len(logLines(t, f)) != 2 {
		t.Fatal("commit's would_refuse reached the log")
	}
}

// stepClock is an event clock a test moves.
type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stepClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func anchors(t *testing.T, s *State) []Anchor {
	t.Helper()
	var out []Anchor
	for _, e := range chainOps(s, OpObserveAnchor) {
		var a Anchor
		check(t, json.Unmarshal([]byte(e.Evidence), &a))
		out = append(out, a)
	}
	return out
}

// AC4: the next command after observations the chain does not cover
// anchors them when the last anchor is older than 15 minutes or 500 or more
// lines behind, in that command's transaction: the last line, its hash and
// the count per operation since the anchor before. Nothing unanchored, no
// anchor.
func TestCommandsAnchorTheObservationLog(t *testing.T) {
	eachLogStore(t, testCommandsAnchorTheObservationLog)
}

func testCommandsAnchorTheObservationLog(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	clock := &stepClock{now: time.Now().UTC()}
	f.EventClock = clock.Now
	stories := 0
	story := func() {
		t.Helper()
		stories++
		if _, err := f.NewStory("bob", StoryFile{Title: fmt.Sprintf("x%d", stories)}); err != nil {
			t.Fatal(err)
		}
	}
	story()
	if a := anchors(t, mustState(t, f)); len(a) != 0 {
		t.Fatalf("anchor with no observation: %+v", a)
	}
	observe := func(op string) {
		t.Helper()
		if _, err := f.Observe(op, id, map[string]any{"harness": "claude"}, false); err != nil {
			t.Fatal(err)
		}
	}
	observe(OpHookRun)
	observe(OpWouldRefuse)
	observe(OpHookRun)
	from := mustState(t, f).Sequence
	story() // no anchor yet: the first is written by this command
	s := mustState(t, f)
	a := anchors(t, s)
	lines := logLines(t, f)
	if len(a) != 1 || a[0].Line != 3 || a[0].Hash != lines[2].Hash || a[0].From != 0 ||
		a[0].Counts[OpHookRun] != 2 || a[0].Counts[OpWouldRefuse] != 1 {
		t.Fatalf("first anchor: %+v", a)
	}
	// One commit: the command's events, then the anchor.
	if ops := chainOps(&State{Events: s.Events[from:]}, "story.new"); len(ops) != 1 || s.Events[len(s.Events)-1].Operation != OpObserveAnchor {
		t.Fatalf("the anchor is not in the command's transaction: %+v", s.Events[from:])
	}
	observe(OpTripwire)
	story() // within 15 minutes and fewer than 500 behind
	if n := len(anchors(t, mustState(t, f))); n != 1 {
		t.Fatalf("%d anchors before 15 minutes", n)
	}
	clock.Add(16 * time.Minute)
	story()
	a = anchors(t, mustState(t, f))
	if len(a) != 2 || a[1].Line != 4 || a[1].From != 3 || len(a[1].Counts) != 1 || a[1].Counts[OpTripwire] != 1 {
		t.Fatalf("aged anchor: %+v", a)
	}
	for range AnchorLines - 1 {
		observe(OpHookRun)
	}
	story()
	if n := len(anchors(t, mustState(t, f))); n != 2 {
		t.Fatal("anchored at 499 lines behind")
	}
	observe(OpHookRun)
	story()
	a = anchors(t, mustState(t, f))
	if len(a) != 3 || a[2].Line != 4+AnchorLines || a[2].Counts[OpHookRun] != AnchorLines {
		t.Fatalf("anchor at 500 behind: %+v", a[len(a)-1])
	}
	clock.Add(16 * time.Minute)
	story() // old, but nothing unanchored
	if n := len(anchors(t, mustState(t, f))); n != 3 {
		t.Fatalf("anchor with nothing unanchored: %d", n)
	}
	if n, err := mustState(t, f).VerifyObservations(); err != nil || n != 4+AnchorLines {
		t.Fatalf("verify: %d %v", n, err)
	}
}

// anchoredLog is a factory with six log lines, all anchored.
func anchoredLog(t *testing.T, store string) (*Factory, string) {
	t.Helper()
	f, id := appliedLedgerIn(t, store)
	for i := range 6 {
		if _, err := f.Observe(OpHookRun, id, map[string]any{"harness": "claude", "i": i}, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.NewStory("bob", StoryFile{Title: "anchor"}); err != nil {
		t.Fatal(err)
	}
	if a := anchors(t, mustState(t, f)); len(a) != 1 || a[0].Line != 6 {
		t.Fatalf("anchor: %+v", a)
	}
	return f, filepath.Join(f.Dir, "observations", "log.jsonl")
}

func rewriteLines(t *testing.T, path string, edit func([][]byte) [][]byte) {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	rows := bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))
	rows = edit(rows)
	check(t, os.WriteFile(path, append(bytes.Join(rows, []byte("\n")), '\n'), 0o600))
}

// AC5: a line changed, removed or reordered after an anchor covered it no
// longer hashes to the anchored chain, and verification names the first
// such line.
func TestVerifyNamesTheFirstTamperedLine(t *testing.T) {
	eachLogStore(t, testVerifyNamesTheFirstTamperedLine)
}

var sqliteTampers = map[string][]string{
	"changed":      {`UPDATE observations SET evidence = replace(evidence, '"i":2', '"i":9') WHERE line = 3`},
	"removed":      {`DELETE FROM observations WHERE line = 4`},
	"reordered":    {`UPDATE observations SET evidence = CASE line WHEN 2 THEN (SELECT evidence FROM observations WHERE line = 5) ELSE (SELECT evidence FROM observations WHERE line = 2) END WHERE line IN (2, 5)`},
	"last changed": {`UPDATE observations SET evidence = replace(evidence, '"i":5', '"i":7') WHERE line = 6`},
	"truncated":    {`DELETE FROM observations WHERE line > 4`},
}

func tamperSQLiteLog(t *testing.T, f *Factory, stmts []string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(f.Dir, LedgerDB))
	check(t, err)
	defer db.Close()
	for _, stmt := range append([]string{"DROP TRIGGER observations_no_update", "DROP TRIGGER observations_no_delete"}, stmts...) {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func testVerifyNamesTheFirstTamperedLine(t *testing.T, store string) {
	cases := []struct {
		name string
		edit func([][]byte) [][]byte
		line uint64
	}{
		{"changed", func(r [][]byte) [][]byte {
			r[2] = bytes.Replace(r[2], []byte(`"i":2`), []byte(`"i":9`), 1)
			return r
		}, 3},
		{"removed", func(r [][]byte) [][]byte { return append(r[:3:3], r[4:]...) }, 4},
		{"reordered", func(r [][]byte) [][]byte { r[1], r[4] = r[4], r[1]; return r }, 2},
		{"last changed", func(r [][]byte) [][]byte {
			r[5] = bytes.Replace(r[5], []byte(`"i":5`), []byte(`"i":7`), 1)
			return r
		}, 6},
		{"truncated", func(r [][]byte) [][]byte { return r[:4] }, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, path := anchoredLog(t, store)
			if _, err := mustState(t, f).VerifyObservations(); err != nil {
				t.Fatalf("untouched: %v", err)
			}
			if store == "sqlite" {
				tamperSQLiteLog(t, f, sqliteTampers[c.name])
			} else {
				rewriteLines(t, path, c.edit)
			}
			_, err := mustState(t, f).VerifyObservations()
			var bad *ObsTampered
			if !errors.As(err, &bad) || bad.Line != c.line || !bad.Anchored || !strings.Contains(err.Error(), "tampered") {
				t.Fatalf("want line %d tampered, got %v", c.line, err)
			}
		})
	}
}

// AC7: a would_refuse in the log is classified by its observation ID; the
// classify event names the ID and the line's hash. A chain would_refuse is
// classified by its sequence as before. Only a person or screener classifies.
func TestClassifyAnObservationByID(t *testing.T) {
	eachLogStore(t, testClassifyAnObservationByID)
}

func testClassifyAnObservationByID(t *testing.T, store string) {
	f, id := appliedLedgerIn(t, store)
	if _, err := f.Observe(OpWouldRefuse, id, map[string]any{"harness": "claude", "rule": "protected-path"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Observe(OpHookRun, id, map[string]any{"harness": "claude"}, false); err != nil {
		t.Fatal(err)
	}
	lines := logLines(t, f)
	if err := f.ClassifyObservation("bob", lines[1].ID, "fp"); err == nil {
		t.Fatal("classified a hook.run")
	}
	if err := f.ClassifyObservation("bob", "obs_missing", "fp"); err == nil {
		t.Fatal("classified a missing observation")
	}
	check(t, f.AddPrincipal("bob", "worker", kernel.Principal{Roles: []string{"developer"}}))
	if err := f.ClassifyObservation("worker", lines[0].ID, "fp"); err == nil {
		t.Fatal("an agent without screener classified")
	}
	check(t, f.ClassifyObservation("bob", lines[0].ID, "fp"))
	s := mustState(t, f)
	cls := chainOps(s, OpClassify)
	var c Classification
	check(t, json.Unmarshal([]byte(cls[len(cls)-1].Evidence), &c))
	if c.Observation != lines[0].ID || c.Hash != lines[0].Hash || c.Class != "fp" || c.Event != 0 || cls[len(cls)-1].Subject != id {
		t.Fatalf("classify event: %+v %+v", cls[len(cls)-1], c)
	}
	if ev := s.Evidence("claude"); ev.WouldRefuse != 1 || ev.Unclassified != 0 || ev.FalsePositives != 1 {
		t.Fatalf("evidence: %+v", ev)
	}
	// A would_refuse in the chain (from satelle commit) by its sequence.
	if _, err := f.Observe(OpWouldRefuse, id, map[string]any{"command": "commit", "rule": "outside-scope"}, false); err != nil {
		t.Fatal(err)
	}
	seq := mustState(t, f).Sequence
	check(t, f.Classify("bob", seq, "tp"))
	if err := f.Classify("bob", seq-1, "tp"); err == nil {
		t.Fatal("classified a non would_refuse event")
	}
}

// AC8: session.seen is deduplicated from the log, and the sessions count
// folds the chain's (recorded before the log) with the log's.
func TestSessionsCountBothSources(t *testing.T) {
	eachLogStore(t, testSessionsCountBothSources)
}

func testSessionsCountBothSources(t *testing.T, store string) {
	f, _ := appliedLedgerIn(t, store)
	check(t, f.update(func(s *State) error { // recorded in the chain before the log existed
		s.record("satelle", OpSessionSeen, "old-1", "", `{"harness":"claude"}`)
		return nil
	}))
	f.Origin.Session = "new-1"
	for range 2 {
		if _, err := f.Observe(OpSessionSeen, "new-1", map[string]any{"harness": "claude"}, true); err != nil {
			t.Fatal(err)
		}
	}
	f.Origin.Session = "new-2"
	if _, err := f.Observe(OpSessionSeen, "new-2", map[string]any{"harness": "claude"}, true); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	if n := len(logLines(t, f)); n != 2 {
		t.Fatalf("log holds %d session.seen, want 2", n)
	}
	if n, err := s.CountObserved(OpSessionSeen); err != nil || n != 3 {
		t.Fatalf("sessions: %d %v", n, err)
	}
	obs, err := s.Observations()
	check(t, err)
	var sessions []string
	for _, o := range obs {
		if o.Operation == OpSessionSeen {
			sessions = append(sessions, o.Subject)
		}
	}
	if strings.Join(sessions, ",") != "old-1,new-1,new-2" {
		t.Fatalf("merged in time order: %v", sessions)
	}
}
