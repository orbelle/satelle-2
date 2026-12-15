package factory

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// driverFixture is an owned ledger whose workflow starts at a judge station
// (review, returning to fix within rounds), with a pooled agent station
// (fix, task code) and agent claude holding developer.
func driverFixture(t *testing.T, rounds int, stories int) *leaseFixture {
	t.Helper()
	x := &leaseFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "review",
		Stations: map[string]kernel.Station{
			"review": {Gates: []string{"judge"}, Failure: "fix", Rounds: rounds, Next: "done"},
			"fix":    {Role: "developer", Task: "code", Worktree: true, Next: "review"},
			"done":   {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	for i := range stories {
		r, err := x.f.NewStory("bob", StoryFile{Title: "story " + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		x.ids = append(x.ids, r.ID)
	}
	return x
}

func TestVerdictWaitIsRecordedOncePassAdvancesObserveRejectAdvances(t *testing.T) {
	x := driverFixture(t, 2, 2)
	a, b := x.ids[0], x.ids[1]
	wait := Verdict{Gate: "judge", Result: "wait", Cause: "judge gates not built"}
	for i, want := range []bool{true, false} {
		wrote, err := x.f.RecordVerdict(a, "review", kernel.Observe, wait)
		if err != nil || wrote != want {
			t.Fatalf("wait %d: wrote %v %v", i, wrote, err)
		}
	}
	if w := x.state().Items[a].CheckWait; w == nil || w.Gate != "judge" || w.Cause != "judge gates not built" {
		t.Fatalf("wait: %+v", w)
	}
	if _, err := x.f.RecordVerdict(a, "elsewhere", kernel.Observe, wait); err == nil {
		t.Fatal("a verdict for another station was recorded")
	}
	if _, err := x.f.RecordVerdict(a, "review", kernel.Observe, Verdict{Gate: "judge", Result: "maybe"}); err == nil {
		t.Fatal("an unknown verdict was recorded")
	}
	if _, err := x.f.RecordVerdict(a, "review", kernel.Observe, Verdict{Gate: "judge", Result: "pass"}); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[a]; !it.Done || it.CheckWait != nil {
		t.Fatalf("pass: %+v", it)
	}
	reject := Verdict{Gate: "judge", Result: "reject", Findings: []Finding{{ID: "scope-creep", Text: "too much"}}}
	if _, err := x.f.RecordVerdict(b, "review", kernel.Observe, reject); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[b]
	if !it.Done || it.Rejections["review"] != 1 || !slices.Contains(x.ops(b), OpWouldRefuse) || slices.Contains(x.ops(b), OpReturn) {
		t.Fatalf("observe reject: %+v %v", it, x.ops(b))
	}
}

func TestEnforcedVerdictReturnsWithinRoundsThenHolds(t *testing.T) {
	x := driverFixture(t, 2, 1)
	id := x.ids[0]
	reject := Verdict{Gate: "judge", Result: "reject", Findings: []Finding{{ID: "untested-path", Text: "no test"}}}
	if _, err := x.f.RecordVerdict(id, "review", kernel.Enforce, reject); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[id]
	if it.Station != "fix" || it.Hold != nil || it.Rejections["review"] != 1 {
		t.Fatalf("return: %+v", it)
	}
	// The driver waits at fix (say no agent is installed), once.
	for i, want := range []bool{true, false} {
		if wrote, err := x.f.DriverWait(id, "fix", "no eligible agent"); err != nil || wrote != want {
			t.Fatalf("driver wait %d: %v %v", i, wrote, err)
		}
	}
	// One holds: rounds 1 means the first rejection is a fault.
	y := driverFixture(t, 1, 1)
	if _, err := y.f.RecordVerdict(y.ids[0], "review", kernel.Enforce, reject); err != nil {
		t.Fatal(err)
	}
	held := y.state().Items[y.ids[0]]
	if held.Hold == nil || held.Hold.Obligation != "judge" || held.Station != "review" || !strings.Contains(held.Hold.Evidence, "untested-path") {
		t.Fatalf("hold: %+v", held.Hold)
	}
}

func TestLapseRedispatchesOnceThenHoldsAsAbandoned(t *testing.T) {
	x := driverFixture(t, 2, 1)
	id := x.ids[0]
	if _, err := x.f.RecordVerdict(id, "review", kernel.Enforce, Verdict{Gate: "judge", Result: "reject"}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`}); err != nil {
		t.Fatal(err)
	}
	ops := x.ops(id)
	if i := slices.Index(ops, OpSelected); i < 0 || ops[i+1] != OpClaim {
		t.Fatalf("selection must precede the claim: %v", ops)
	}
	if _, err := x.f.Lapse(id, 1, LapseExpired, 1, nil); err == nil {
		t.Fatal("a live lease lapsed")
	}
	x.clock = x.clock.Add(LeaseSeconds*time.Second + time.Second)
	held, err := x.f.Lapse(id, 1, LapseExpired, 1, map[string]any{"until": 1})
	if err != nil || held {
		t.Fatalf("first lapse: %v %v", held, err)
	}
	if s := x.state(); s.Items[id].Lease != nil || s.Lapses(id) != 1 {
		t.Fatalf("after the first lapse: %+v %d", s.Items[id].Lease, s.Lapses(id))
	}
	if _, err := x.f.Lapse(id, 1, LapseExpired, 1, nil); !errors.Is(err, ErrFenced) {
		t.Fatalf("a lapse is settled once: %v", err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, 2, map[string]string{"agent": "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, 1, nil); err == nil {
		t.Fatal("a launch under a stale epoch was recorded")
	}
	held, err = x.f.Lapse(id, 2, LapseEnded, 1, nil)
	if err != nil || !held {
		t.Fatalf("second lapse: %v %v", held, err)
	}
	it := x.state().Items[id]
	if it.Hold == nil || it.Hold.Obligation != "abandoned" || it.Hold.Role != "developer" {
		t.Fatalf("hold: %+v", it.Hold)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil {
		t.Fatal("a held story was claimed")
	}
}
