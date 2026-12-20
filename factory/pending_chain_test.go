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
	if again, err = x.apply(tipC, true); err != nil || !slices.Equal(again.Pending.Waits, x.state().ApplyBlockers()) || len(again.Pending.Waits) != 0 {
		t.Fatalf("AC3: at update, policy apply names %+v (%v), status names %v", again.Pending, err, x.state().ApplyBlockers())
	}
}

func TestAC4TheOverdueEvidenceNamesThePresentationOfAStoryWaitingAtACheckStation(t *testing.T) {
	x := newPendingFixture(t, pendingChecked())
	id := x.presentOn("waiting", "checked")
	x.pass(id, polA)
	x.at(id, "unit")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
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
}
