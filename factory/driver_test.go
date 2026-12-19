package factory

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// driverFixture is an owned ledger whose workflow starts at start: fix (a
// pooled agent station, task code, worktree) or review (a judge station
// returning to fix), with agent claude holding developer.
func driverFixture(t *testing.T, start string, stories int) *leaseFixture {
	t.Helper()
	x := &leaseFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: start,
		Stations: map[string]kernel.Station{
			"review": {Gates: []string{"judge"}, Failure: "fix", Rounds: 2, Next: "done"},
			"fix":    {Role: "developer", Task: "code", Worktree: true, Next: "review"},
			"done":   {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	for i := range stories {
		r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "story " + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		x.ids = append(x.ids, r.ID)
	}
	return x
}

// S10 rework item 4: the driver's judge seam records waits only. A bare
// pass or rejection (no reviewed presentation, no per-gate results) is
// refused and the story does not move; a wait is recorded once.
func TestJudgeSeamRecordsWaitsOnly(t *testing.T) {
	x := driverFixture(t, "review", 1)
	id := x.ids[0]
	for _, v := range []Verdict{{Gate: "judge", Result: "pass"}, {Gate: "judge", Result: "reject", Findings: []Finding{{ID: "x", Text: "y"}}}, {Gate: "judge", Result: "maybe"}} {
		if _, err := x.f.RecordVerdict(id, "review", v); !errors.Is(err, ErrUnguardedVerdict) {
			t.Fatalf("%s: %v", v.Result, err)
		}
	}
	if it := x.state().Items[id]; it.Station != "review" || it.Done || len(it.Rejections) != 0 || slices.Contains(x.ops(id), OpGateResult) {
		t.Fatalf("a bare verdict moved the story: %+v %v", it, x.ops(id))
	}
	wait := Verdict{Gate: "judge", Result: "wait", Cause: "judge gates not built"}
	for i, want := range []bool{true, false} {
		wrote, err := x.f.RecordVerdict(id, "review", wait)
		if err != nil || wrote != want {
			t.Fatalf("wait %d: wrote %v %v", i, wrote, err)
		}
	}
	if w := x.state().Items[id].CheckWait; w == nil || w.Gate != "judge" || w.Cause != "judge gates not built" {
		t.Fatalf("wait: %+v", w)
	}
	if _, err := x.f.RecordVerdict(id, "elsewhere", wait); err == nil {
		t.Fatal("a wait for another station was recorded")
	}
	if _, err := x.f.RecordVerdict(id, "review", Verdict{Gate: "undeclared", Result: "wait"}); err == nil {
		t.Fatal("a wait for an undeclared gate was recorded")
	}
	// A driver wait elsewhere is recorded once too.
	y := driverFixture(t, "fix", 1)
	for i, want := range []bool{true, false} {
		if wrote, err := y.f.DriverWait(y.ids[0], "fix", "no eligible agent"); err != nil || wrote != want {
			t.Fatalf("driver wait %d: %v %v", i, wrote, err)
		}
	}
}

func TestLapseRedispatchesOnceThenHoldsAsAbandoned(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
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
	if err := x.f.RecordLaunch(id, 2, Run{Session: id + "-2"}, map[string]string{"agent": "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, 1, Run{}, nil); err == nil {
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

func TestLapseAC2ABlockedWorktreeAfterAPriorLapseHoldsWithTheCauseAndPathsNotAsAbandoned(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	if _, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`}); err != nil {
		t.Fatal(err)
	}
	if held, err := x.f.Lapse(id, 1, LapseEnded, 1, nil); err != nil || held {
		t.Fatalf("first lapse: %v %v", held, err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`}); err != nil {
		t.Fatal(err)
	}
	why := "the story's worktree cannot be prepared: worktree /wt/x holds uncommitted changes (README.md)"
	held, err := x.f.Lapse(id, 2, LapseBlocked, 1, map[string]any{"reason": why, "member": "self", "blocked": "uncommitted changes", "paths": []string{"README.md"}})
	if err != nil || !held {
		t.Fatalf("blocked lapse: %v %v", held, err)
	}
	s := x.state()
	it := s.Items[id]
	if it.Lease != nil || it.Hold == nil || it.Hold.Obligation != LaunchFailed || it.Hold.Role != "developer" {
		t.Fatalf("hold %+v lease %+v", it.Hold, it.Lease)
	}
	for _, want := range []string{`"blocked":"uncommitted changes"`, `"paths":["README.md"]`, `"member":"self"`, `"why":"the story's worktree cannot be prepared`} {
		if !strings.Contains(it.Hold.Evidence, want) {
			t.Fatalf("hold evidence %s lacks %s", it.Hold.Evidence, want)
		}
	}
	if ops := x.ops(id); slices.Contains(ops, OpFault) {
		t.Fatalf("the blocked worktree was recorded as abandoned: %v", ops)
	}
	if wrote, err := x.f.ReleaseLaunchHold(id, "the worktree is clean"); err != nil || !wrote || x.state().Items[id].Hold != nil {
		t.Fatalf("release: %v %v", wrote, err)
	}
}

// S10 rework round 2 item 3: a launched session is a small state machine
// in the ledger, and until it is confirmed stopped neither the driver nor
// an operator may claim the item, even after its lease is settled.
func TestAnUnresolvedSessionFencesEveryClaim(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	id := x.ids[0]
	if err := x.f.AddPrincipal("bob", "bob", kernel.Principal{Person: true, Roles: []string{"owner", "operator"}}); err != nil {
		t.Fatal(err)
	}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, a.Lease.Epoch, Run{Session: id + "-1", Launcher: "headless"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{RunStopping} {
		if _, err := x.f.SetRunState(id, 1, bad, 0, ""); err == nil {
			t.Fatalf("starting moved to %s", bad)
		}
	}
	if wrote, err := x.f.SetRunState(id, 1, RunLive, 4242, ""); err != nil || !wrote {
		t.Fatal(wrote, err)
	}
	if wrote, _ := x.f.SetRunState(id, 1, RunLive, 4242, ""); wrote {
		t.Fatal("the same state was recorded twice")
	}
	x.clock = x.clock.Add(LeaseSeconds*time.Second + time.Second)
	if _, err := x.f.Lapse(id, 1, LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.SetRunState(id, 1, RunUnknown, 0, "probe failed"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		actor       string
		interactive bool
	}{{"claude", false}, {"bob", true}} {
		if _, err := x.f.Claim(c.actor, Claim{Item: id, Interactive: c.interactive}); err == nil || !strings.Contains(err.Error(), "confirmed stopped") {
			t.Fatalf("%s claimed past an unknown session: %v", c.actor, err)
		}
	}
	if _, err := x.f.SetRunState(id, 1, RunStopped, 0, "gone"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.SetRunState(id, 1, RunLive, 0, ""); err == nil {
		t.Fatal("a stopped session came back")
	}
	b, err := x.f.Claim("bob", Claim{Item: id, Interactive: true})
	if err != nil || b.Lease.Epoch != 2 {
		t.Fatalf("claim after the stop: %v", err)
	}
	if err := x.f.RecordLaunch(id, 2, Run{Session: "driven"}, nil); err == nil || !errors.Is(err, ErrFenced) {
		t.Fatalf("a driver launch on an interactive lease: %v", err)
	}
	if got := strings.Join(x.ops(id), ","); got != "story.new,story.confirm,item.place,claim,session.launch,session.state,lease.lapse,session.state,session.state,claim" {
		t.Fatalf("history: %s", got)
	}
}
