package factory

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func pendingChecked() kernel.Flow {
	return kernel.Flow{Name: "checked", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":   {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "unit"},
			"unit":   {Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "update"},
			"update": {Action: "rebase", Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "review"},
			"review": {Gates: []string{"look"}, Failure: "code", Rounds: 3, Next: "done"},
			"done":   {Terminal: true},
		}}
}

func (x *pendingFixture) rebase(id string) {
	x.t.Helper()
	if err := x.f.RecordRebase(x.state(), id, Rebase{Station: "update", From: tipB, Main: polA, Revision: tipB, Base: polA}); err != nil {
		x.t.Fatal(err)
	}
}

func (x *pendingFixture) at(id, station string) {
	x.t.Helper()
	if it := x.state().Items[id]; it.Station != station {
		x.t.Fatalf("%s at %s, want %s", id, it.Station, station)
	}
}

func TestAC1APresentationMadeBeforeThePendingApplyKeepsItsGateRunsAtTheStationsAfterIt(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	moved := x.presentOn("moved", "checked")
	x.pass(moved, polA)
	x.at(moved, "unit")
	presented := x.presentOn("presented", "checked")
	rep, err := x.apply(tipC, true)
	if err != nil || rep.Pending == nil || !slices.Equal(rep.Pending.Waits, sortedIDs(moved, presented)) {
		t.Fatalf("AC1: when-clear with a story at a check station and one presented: %+v %v", rep.Pending, err)
	}
	later := x.presentOn("later", "checked")
	s := x.state()
	if !slices.Equal(s.ApplyBlockers(), sortedIDs(moved, presented)) || !s.GateRunAllowed(moved) || !s.GateRunAllowed(presented) || s.GateRunAllowed(later) {
		t.Fatalf("AC1: blockers %v; later may run gates: %v", s.ApplyBlockers(), s.GateRunAllowed(later))
	}

	x.pass(presented, polA)
	x.at(presented, "unit")
	if s := x.state(); !s.GateRunAllowed(presented) || !slices.Contains(s.ApplyBlockers(), presented) {
		t.Fatalf("AC1: %s was paused at unit, its gate run not started: blockers %v", presented, s.ApplyBlockers())
	}
	x.pass(presented, polA)
	x.at(presented, "update")
	if s := x.state(); !s.GateRunAllowed(presented) {
		t.Fatalf("AC1: %s was paused before its rebase: blockers %v", presented, s.ApplyBlockers())
	}
	x.rebase(presented)
	if s := x.state(); !s.GateRunAllowed(presented) || s.Items[presented].Git.Presented.Seq <= s.Pending.Seq {
		t.Fatalf("AC1: %s was paused after its rebase re-presented it: blockers %v", presented, s.ApplyBlockers())
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err == nil || !strings.Contains(err.Error(), presented) || !strings.Contains(err.Error(), moved+" at unit") {
		t.Fatalf("AC1: applied while %s and %s wait on their gates: %v", moved, presented, err)
	}
	x.pass(presented, polA)
	x.at(presented, "review")
	if s := x.state(); s.GateRunAllowed(presented) || slices.Contains(s.ApplyBlockers(), presented) {
		t.Fatalf("AC1: a review station holds the apply: blockers %v", s.ApplyBlockers())
	}
	x.pass(moved, polA)
	x.rebase(moved)
	x.pass(moved, polA)
	x.at(moved, "review")
	if s := x.state(); len(s.ApplyBlockers()) != 0 {
		t.Fatalf("AC2: blockers %v once every presentation made before it passed its check gates", s.ApplyBlockers())
	}
	if rep, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err != nil || rep.Revision != tipC {
		t.Fatalf("AC2: the pending apply with none waiting: %+v %v", rep, err)
	}
	if s := x.state(); s.Policy.Revision != tipC || s.Pending != nil || !s.GateRunAllowed(later) {
		t.Fatalf("AC2: policy %s pending %+v", s.Policy.Revision, s.Pending)
	}
}

func TestAC1AReturnedStoryPresentedAgainAfterThePendingApplyIsPaused(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	id := x.presentOn("returned", "checked")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	x.pass(id, polA)
	x.at(id, "unit")
	if err := x.f.Return("bob", id, "rework"); err != nil {
		t.Fatal(err)
	}
	if s := x.state(); len(s.ApplyBlockers()) != 0 {
		t.Fatalf("AC1: a returned story still blocks: %v", s.ApplyBlockers())
	}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, a.Lease.Epoch, tipB); err != nil {
		t.Fatal(err)
	}
	if s := x.state(); s.GateRunAllowed(id) || len(s.ApplyBlockers()) != 0 {
		t.Fatalf("AC1: a presentation made after the pending apply runs its gates: blockers %v", s.ApplyBlockers())
	}
}

func TestAC3ARepeatedWhenClearNamesTheStoriesStatusNames(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	one, two := x.presentOn("one", "checked"), x.presentOn("two", "checked")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		x.pass(one, polA)
	}
	x.rebase(one)
	x.pass(one, polA)
	x.at(one, "review")
	s := x.state()
	again, err := x.apply(tipC, true)
	if err != nil || again.Pending == nil {
		t.Fatalf("AC3: a repeated when-clear: %+v %v", again.Pending, err)
	}
	if !slices.Equal(again.Pending.Waits, s.ApplyBlockers()) || !slices.Equal(again.Pending.Waits, []string{two}) {
		t.Fatalf("AC3: policy apply names %v, status names %v", again.Pending.Waits, s.ApplyBlockers())
	}
	x.pass(two, polA)
	x.pass(two, polA)
	if again, err = x.apply(tipC, true); err != nil || !slices.Equal(again.Pending.Waits, x.state().ApplyBlockers()) || !slices.Equal(again.Pending.Waits, []string{two}) {
		t.Fatalf("AC3: at update, policy apply names %+v (%v), status names %v", again.Pending, err, x.state().ApplyBlockers())
	}
}

func TestAC1AStoryPresentedBeforeOriginsWereRecordedKeepsItsRebaseGateRunAfterThePendingApply(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	legacy := x.presentOn("legacy", "checked")
	presented := x.state().Items[legacy].Git.Presented.Seq
	if err := x.f.update(func(s *State) error {
		s.touch(legacy)
		s.Items[legacy].Git.Origin = 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := x.state().Items[legacy].Git.Origin; got != 0 {
		t.Fatalf("the fixture keeps origin %d", got)
	}
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	x.pass(legacy, polA)
	x.pass(legacy, polA)
	x.at(legacy, "update")
	x.rebase(legacy)
	s := x.state()
	if g := s.Items[legacy].Git; g.Presented.Seq <= s.Pending.Seq || g.Origin != presented {
		t.Fatalf("AC1: after the rebase presented %+v origin %d, want origin %d", g.Presented, g.Origin, presented)
	}
	if !slices.Equal(s.ApplyBlockers(), []string{legacy}) || !s.GateRunAllowed(legacy) {
		t.Fatalf("AC1: a story presented before the pending apply was dropped after its rebase: blockers %v", s.ApplyBlockers())
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err == nil || !strings.Contains(err.Error(), legacy) {
		t.Fatalf("AC2: applied while %s waits on its rebase gates: %v", legacy, err)
	}
}

func TestAC4TheOverdueEvidenceNamesThePresentationOfAStoryWaitingAtACheckStation(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	id := x.presentOn("waiting", "checked")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	x.pass(id, polA)
	x.at(id, "unit")
	s := x.state()
	if s.Items[id].Git.Presented != nil {
		t.Fatalf("the fixture keeps the presentation at unit: %+v", s.Items[id].Git.Presented)
	}
	want := id + " at unit (presented " + short(tipB) + " at code under policy " + short(polA) + ")"
	if got := s.describeWaiting(s.ApplyBlockers()); got != want {
		t.Fatalf("AC4: waiting reads %q, want %q", got, want)
	}
	x.clock = x.clock.Add(11 * time.Minute)
	if wrote, err := x.f.RecordApplyOverdue(s.Pending.Seq, kernel.Driver{}.ApplyLimit(), ""); !wrote || err != nil {
		t.Fatalf("AC4: overdue %v %v", wrote, err)
	}
	andons := eventsOf(x.state(), OpApplyOverdue)
	if len(andons) != 1 || !strings.Contains(andons[0].Evidence, want) || strings.Contains(andons[0].Evidence, "presented  at") {
		t.Fatalf("AC4: the andon reads %+v", andons)
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err == nil || !strings.Contains(err.Error(), id+" at unit") {
		t.Fatalf("AC4: the pending refusal reads %v", err)
	}
}
