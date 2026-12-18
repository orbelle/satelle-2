package factory

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// racer is the file store at a factory's Dir without its whole-transaction
// lock: before a commit, move may run another writer's command on the same
// ledger, so the commit is refused as stale and transact runs the command
// again on the new head (AC3).
type racer struct {
	fs      *FileStore
	commits int
	move    func(commit int) error // before every commit, numbered from 1
}

func (r *racer) LoadHead() (Head, *State, error) { return r.fs.LoadHead() }
func (r *racer) ReadEvents(after uint64, limit int) ([]Event, error) {
	return r.fs.ReadEvents(after, limit)
}

func (r *racer) Commit(head Head, events []Event, state *State) error {
	r.commits++
	if r.move != nil {
		if err := r.move(r.commits); err != nil {
			return err
		}
	}
	return r.fs.Commit(head, events, state)
}

// racing is f writing through a racer, and the other writer on its ledger.
func racing(f *Factory, move func(other *Factory, commit int) error) (*Factory, *racer) {
	other := *f
	r := &racer{fs: NewFileStore(f.Dir)}
	r.move = func(n int) error { return move(&other, n) }
	g := *f
	g.Store = r
	return &g, r
}

// unrelated moves the head with an event no command reads.
func unrelated(other *Factory, n int) error {
	_, err := other.Observe("test.race", "", map[string]int{"n": n}, false)
	return err
}

// onCommits moves the head before the numbered commits only.
func onCommits(move func(*Factory, int) error, commits ...int) func(*Factory, int) error {
	return func(other *Factory, n int) error {
		if !slices.Contains(commits, n) {
			return nil
		}
		return move(other, n)
	}
}

func lastOp(t *testing.T, f *Factory, op string) Event {
	t.Helper()
	s := mustState(t, f)
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Operation == op {
			return s.Events[i]
		}
	}
	t.Fatalf("no %s event", op)
	return Event{}
}

// AC3: a command refused as stale runs again from the start: what an
// aborted attempt collected (EnableDriver's parked items) is not carried
// into the commit or the answer, and when the other writer already did the
// same, the answer is what the retry found, not what the aborted attempt did.
func TestStaleRetryEnableDriverStartsOver(t *testing.T) {
	f, _ := trainLedger(t)
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "placed early", Body: "## Intent\nearly\n"})
	if err != nil {
		t.Fatal(err)
	}
	g, race := racing(f, onCommits(unrelated, 1))
	parked, err := g.EnableDriver(false)
	if err != nil || !slices.Equal(parked, []string{r.ID}) || race.commits != 2 {
		t.Fatalf("enable after a stale commit parked %v (%d commits): %v", parked, race.commits, err)
	}
	var ev struct{ Parked []string }
	if err := json.Unmarshal([]byte(lastOp(t, f, OpDriverEnabled).Evidence), &ev); err != nil || !slices.Equal(ev.Parked, []string{r.ID}) {
		t.Fatalf("driver.enabled records %v: %v", ev.Parked, err)
	}

	// The other writer enables the driver first: the retry changes nothing
	// and parked nothing.
	f, _ = trainLedger(t)
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "placed early", Body: "## Intent\nearly\n"}); err != nil {
		t.Fatal(err)
	}
	g, _ = racing(f, onCommits(func(other *Factory, _ int) error {
		_, err := other.EnableDriver(false)
		return err
	}, 1))
	if parked, err := g.EnableDriver(false); err != nil || len(parked) != 0 {
		t.Fatalf("enable that lost to another reported parked %v: %v", parked, err)
	}
}

// AC3: applyPolicy's report holds each placement once after a retry.
func TestStaleRetryApplyPolicyReportsOnce(t *testing.T) {
	f := ownedLedger(t)
	waiting, err := raiseConfirmed(f, "bob", StoryFile{Title: "unplaced docs", Member: "satelle-2", Category: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	lost, err := raiseConfirmed(f, "bob", StoryFile{Title: "unplaced", Member: "nobody"})
	if err != nil {
		t.Fatal(err)
	}
	p := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"))
	p.Members["satelle-2"] = kernel.Member{DefaultWorkflow: "delivery", Workflows: map[string]string{"docs": "docs"}}
	g, race := racing(f, onCommits(unrelated, 1, 2))
	rep, err := g.ApplyPolicy("bob", "", source(p, revA, nil))
	if err != nil || race.commits != 3 {
		t.Fatalf("apply (%d commits): %v", race.commits, err)
	}
	if len(rep.Placed) != 1 || rep.Placed[0].Item != waiting.ID || len(rep.Unplaced) != 1 || rep.Unplaced[0].Item != lost.ID {
		t.Fatalf("report after two stale commits: %+v", rep)
	}
}

// AC3: a fault whose correction lost to another writer's correction of the
// same signature reports none: the aborted attempt's correction was never
// committed.
func TestStaleRetryRecordFaultReportsOnlyCommittedCorrection(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(jidokaPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"a", "b", "c"} {
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	fault := FaultReport{Gate: "unit", Findings: []string{"TestHolder"}, Cause: "rounds", Evidence: "log"}
	if _, err := f.RecordFault("bob", ids[0], fault); err != nil {
		t.Fatal(err)
	}
	var theirs string
	g, race := racing(f, onCommits(func(other *Factory, _ int) error {
		var err error
		theirs, err = other.RecordFault("bob", ids[2], fault)
		return err
	}, 1))
	opened, err := g.RecordFault("bob", ids[1], fault)
	if err != nil || theirs == "" || race.commits != 2 {
		t.Fatalf("fault (%d commits), theirs %q: %v", race.commits, theirs, err)
	}
	s := mustState(t, f)
	if opened != "" || corrections(s) != 1 || s.Items[theirs] == nil {
		t.Fatalf("reported correction %q (in ledger: %v), %d corrections", opened, s.Items[opened] != nil, corrections(s))
	}
}

// AC3: a command that reports whether it wrote says false when the retry
// found the other writer had already written the same.
func TestStaleRetryWroteReportsTheCommit(t *testing.T) {
	x := driverFixture(t, "review", 1)
	id := x.ids[0]
	same := func(cmd func(f *Factory) (bool, error)) func(*Factory, int) error {
		return onCommits(func(other *Factory, _ int) error {
			wrote, err := cmd(other)
			if err == nil && !wrote {
				err = fmt.Errorf("the other writer did not write")
			}
			return err
		}, 1)
	}
	cases := []struct {
		name string
		cmd  func(f *Factory) (bool, error)
	}{
		{"RecordVerdict", func(f *Factory) (bool, error) {
			return f.RecordVerdict(id, "review", Verdict{Gate: "judge", Result: "wait", Cause: "judge gates not built"})
		}},
		{"DriverWait", func(f *Factory) (bool, error) { return f.DriverWait(id, "review", "no agent") }},
		// A hook observation appends to the observation log, not the chain,
		// so it has no transaction to race; an enforce refusal on an item
		// stays in the chain (obslog_test.go).
		{"Observe", func(f *Factory) (bool, error) {
			return f.Observe(OpRefused, id, map[string]string{"harness": "claude"}, true)
		}},
		{"LaunchHold", func(f *Factory) (bool, error) { return f.LaunchHold(id, "review", "no executable", nil) }},
		{"ReleaseLaunchHold", func(f *Factory) (bool, error) { return f.ReleaseLaunchHold(id, "fixed") }},
		{"DriverHold", func(f *Factory) (bool, error) { return f.DriverHold(id, "review", "not built") }},
	}
	for _, c := range cases {
		before := len(mustState(t, x.f).Events)
		g, race := racing(x.f, same(c.cmd))
		wrote, err := c.cmd(g)
		if err != nil || wrote || race.commits != 1 {
			t.Fatalf("%s after the other writer wrote the same: wrote %v (%d commits): %v", c.name, wrote, race.commits, err)
		}
		if n := len(mustState(t, x.f).Events) - before; n != 1 {
			t.Fatalf("%s: %d events, want the other writer's one", c.name, n)
		}
	}
}

// AC3: a token revoked under a retry is revoked once: the file the aborted
// attempt removed is not read again.
func TestStaleRetryRevokesTokenOnce(t *testing.T) {
	f := ownedLedger(t)
	tok := Token{ID: strings.Repeat("ab", 32), Principal: "bob"}
	if err := f.ChangeToken("bob", tok, false); err != nil {
		t.Fatal(err)
	}
	g, race := racing(f, onCommits(unrelated, 1))
	if err := g.ChangeToken("bob", Token{ID: tok.ID}, true); err != nil || race.commits != 2 {
		t.Fatalf("revoke after a stale commit (%d commits): %v", race.commits, err)
	}
	if e := lastOp(t, f, "token.rm"); e.Subject != "bob" {
		t.Fatalf("token.rm names %q", e.Subject)
	}
	if left, err := f.tokens(); err != nil || len(left) != 0 {
		t.Fatalf("tokens left %v: %v", left, err)
	}
}

// AC3: an integration result committed after two stale refusals points at
// its own integrate event: each retry shifts the result by the head's
// movement once, from the result as run.
func TestStaleRetryIntegrationSequenceShiftsOnce(t *testing.T) {
	f, _ := deliveryTestFactory(t)
	deliveryTestApproved(t, f, "story", "input.txt", "original bytes")
	deliveryTestGoal(t, f)
	candidate := deliveryTestDo(t, f, "scheduler", Command{Op: "build", ID: "candidate", Items: []string{"story"}}).Candidate
	// Commit 1 revokes the previous verdict; commits 2 and 3 of the result
	// are refused as stale, commit 4 lands.
	g, race := racing(f, onCommits(unrelated, 2, 3))
	if _, err := g.Do("tester", Command{Op: "integrate", ID: candidate.ID}); err != nil || race.commits != 4 {
		t.Fatalf("integrate (%d commits): %v", race.commits, err)
	}
	s := mustState(t, f)
	in := s.Candidates[candidate.ID].Integration
	if in == nil || in.Sequence == 0 || in.Sequence > s.Sequence {
		t.Fatalf("integration: %+v at head %d", in, s.Sequence)
	}
	if e := s.Events[in.Sequence-1]; e.Operation != "integrate" || e.Subject != candidate.ID {
		t.Fatalf("integration points at event %d %s %s", in.Sequence, e.Operation, e.Subject)
	}
}
