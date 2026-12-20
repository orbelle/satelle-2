package factory

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func probedFlow() kernel.Flow {
	return kernel.Flow{Name: "probed", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "unit"},
			"unit": {Gates: []string{"probe"}, Failure: "code", Rounds: 3, Next: "done"},
			"done": {Terminal: true},
		}}
}

func newProbedFixture(t *testing.T) *pendingFixture {
	t.Helper()
	gates := map[string]kernel.Gate{"inside": {Kind: "check", Builtin: "scope"}, "probe": {Kind: "check", Builtin: "scope"}, "look": {Kind: "judge"}}
	x := newPendingFixtureOf(t, gates, probedFlow())
	x.proc.Gates = maps.Clone(gates)
	x.proc.Gates["probe"] = kernel.Gate{Kind: "check", Builtin: "scope", Timeout: "5m"}
	return x
}

func (x *pendingFixture) passProbe(id, policy string) error {
	return x.f.RecordChecks(x.state(), id, []CheckResult{{Kind: "check", Gate: "probe", Result: "pass", Policy: policy,
		Revision: tipB, Base: polA, Output: x.sum, GateDigest: BlobDigest([]byte("probe"))}})
}

func TestAC1APendingApplyPausesOnlyTheGateRunsAtTheStationsItsChangeTouches(t *testing.T) {
	x := newProbedFixture(t)
	atUnit := x.presentOn("at unit", "probed")
	x.pass(atUnit, polA)
	x.at(atUnit, "unit")
	atCode := x.presentOn("at code", "probed")
	rep, err := x.apply(tipC, true)
	if err != nil || rep.Pending == nil || !slices.Equal(rep.Pending.Waits, []string{atUnit}) {
		t.Fatalf("AC1: when-clear with %s due at the changed unit: %+v %v", atUnit, rep.Pending, err)
	}
	p := x.state().Pending
	if !p.Scoped || !slices.Equal(p.Gates, []string{"probe"}) || !slices.Equal(p.Stations, []string{"probed/unit"}) {
		t.Fatalf("AC1: the pending apply touches %+v", p)
	}
	if s := x.state(); !s.GateRunAllowed(atCode) || s.GateRunAllowed(atUnit) {
		t.Fatalf("AC1: %s at code may run: %v; %s at unit may run: %v", atCode, s.GateRunAllowed(atCode), atUnit, s.GateRunAllowed(atUnit))
	}
	x.pass(atCode, polA)
	x.at(atCode, "unit")
	if s := x.state(); s.GateRunAllowed(atCode) || !slices.Equal(s.ApplyBlockers(), []string{atUnit}) {
		t.Fatalf("AC1: at unit %s may run: %v; the apply waits for %v", atCode, s.GateRunAllowed(atCode), s.ApplyBlockers())
	}
}

func TestAC1AnUnchangedProcessAppliedWhenClearAppliesAtOnce(t *testing.T) {
	x := newProbedFixture(t)
	x.proc.Gates["probe"] = kernel.Gate{Kind: "check", Builtin: "scope"}
	x.presentOn("due", "probed")
	rep, err := x.apply(tipC, true)
	if err != nil || rep.Pending != nil || rep.Revision != tipC || x.state().Policy.Revision != tipC {
		t.Fatalf("AC1: a change that touches no gate run: %+v %v", rep, err)
	}
}

func TestAC3AnUnchangedGateRunInFlightAcrossTheApplyIsRecordedAndAChangedOneIsNot(t *testing.T) {
	x := newProbedFixture(t)
	atUnit := x.presentOn("at unit", "probed")
	x.pass(atUnit, polA)
	atCode := x.presentOn("at code", "probed")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	before := x.state()
	if rep, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err != nil || rep.Revision != tipC {
		t.Fatalf("AC3: the pending apply with %s due but not in flight: %+v %v", atUnit, rep, err)
	}
	if err := x.f.RecordChecks(before, atCode, []CheckResult{{Kind: "check", Gate: "inside", Result: "pass", Policy: polA,
		Revision: tipB, Base: polA, Output: x.sum, GateDigest: BlobDigest([]byte("inside"))}}); err != nil {
		t.Fatalf("AC3: the unchanged scope run of %s begun before the apply was not recorded: %v", atCode, err)
	}
	x.at(atCode, "unit")
	if err := x.f.RecordChecks(before, atUnit, []CheckResult{{Kind: "check", Gate: "probe", Result: "pass", Policy: polA,
		Revision: tipB, Base: polA, Output: x.sum, GateDigest: BlobDigest([]byte("probe"))}}); !errors.Is(err, errChanged) {
		t.Fatalf("AC3: the changed probe run of %s under the earlier policy was recorded: %v", atUnit, err)
	}
	if err := x.passProbe(atUnit, tipC); err != nil {
		t.Fatalf("AC3: the probe run under the applied policy: %v", err)
	}
	x.at(atUnit, "done")
}

func TestAC1AJudgeAndAScopeGateWhoseWriterScopeChangedAreTouchedAndOtherRunsAreKept(t *testing.T) {
	flow := kernel.Flow{Name: "probed", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":   {Role: "developer", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "unit"},
			"unit":   {Gates: []string{"probe"}, Next: "fence"},
			"fence":  {Gates: []string{"inside"}, Next: "review"},
			"review": {Gates: []string{"look"}, Next: "done"},
			"done":   {Terminal: true},
		}}
	gates := map[string]kernel.Gate{"inside": {Kind: "check", Builtin: "scope"}, "probe": {Kind: "check", Command: "test"}, "look": {Kind: "judge", Skill: "review"}}
	was := &AppliedPolicy{Workflows: map[string]kernel.Flow{"probed": flow}, Gates: gates, Commands: map[string]map[string]string{"self": {"test": "go test"}}}
	now := process(flow)
	now.Gates = gates
	now.Members["self"] = kernel.Member{Commands: map[string]string{"test": "go test"}}
	if got := touchedBy(was, now); !slices.Equal(got.stations, []string{"probed/review"}) || !slices.Equal(got.gates, []string{"look"}) {
		t.Fatalf("AC1: an unchanged process touches %+v", got)
	}
	narrowed := kernel.Flow{Name: flow.Name, Kind: flow.Kind, Prefix: flow.Prefix, Version: 2, Start: flow.Start, Stations: maps.Clone(flow.Stations)}
	code := narrowed.Stations["code"]
	code.Scope = kernel.Scope{Write: []string{"src/**"}}
	narrowed.Stations["code"] = code
	now.Workflows = map[string]kernel.Flow{"probed": narrowed}
	got := touchedBy(was, now)
	if !slices.Equal(got.stations, []string{"probed/code", "probed/fence", "probed/review"}) || !slices.Contains(got.kept, "probed/unit") {
		t.Fatalf("AC1: a narrowed writer scope touches %+v", got)
	}
	now.Workflows = map[string]kernel.Flow{"probed": flow}
	now.Members["self"] = kernel.Member{Commands: map[string]string{"test": "go test -race"}}
	if got := touchedBy(was, now); !slices.Equal(got.stations, []string{"probed/review", "probed/unit"}) || !slices.Equal(got.gates, []string{"look", "probe"}) {
		t.Fatalf("AC1: a changed member command touches %+v", got)
	}
}

func TestAC3ApprovalAssessAndScriptGatesAreTouchedByEveryApply(t *testing.T) {
	flow := kernel.Flow{Name: "probed", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":    {Role: "developer", Worktree: true, Next: "unit"},
			"unit":    {Gates: []string{"probe"}, Next: "tier"},
			"tier":    {Gates: []string{"tiered"}, Next: "assess"},
			"assess":  {Gates: []string{"risk"}, Next: "approve"},
			"approve": {Gates: []string{"approval"}, Next: "done"},
			"done":    {Terminal: true},
		}}
	gates := map[string]kernel.Gate{"probe": {Kind: "check", Command: "test"}, "tiered": {Kind: "check", Command: "tier"},
		"risk": {Kind: kernel.AssessKind}, "approval": {Kind: "approval"}}
	commands := map[string]string{"test": "go test", "tier": "sh {scripts}/tier.sh"}
	was := &AppliedPolicy{Workflows: map[string]kernel.Flow{"probed": flow}, Gates: gates, Commands: map[string]map[string]string{"self": commands}}
	now := process(flow)
	now.Gates = gates
	now.Members["self"] = kernel.Member{Commands: maps.Clone(commands)}
	got := touchedBy(was, now)
	if !slices.Equal(got.stations, []string{"probed/approve", "probed/assess", "probed/tier"}) || !slices.Equal(got.gates, []string{"approval", "risk", "tiered"}) {
		t.Fatalf("AC3: an apply that may change skills, rosters, constitutions or scripts touches %+v", got)
	}
	if !slices.Contains(got.kept, "probed/unit") || !slices.Contains(got.kept, "probed/code") {
		t.Fatalf("AC3: an unchanged command gate is not kept: %+v", got)
	}
}

func TestAC4StatusKeepsAChangedRunRetryingAfterAQueueWaitAndDropsAPausedOne(t *testing.T) {
	x := newProbedFixture(t)
	atUnit := x.presentOn("at unit", "probed")
	x.pass(atUnit, polA)
	x.at(atUnit, "unit")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	if err := x.f.update(func(s *State) error {
		s.touch(atUnit)
		s.Items[atUnit].CheckWait = &CheckWait{Gate: "probe", Cause: "queue", Policy: polA}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := x.state().ApplyBlockers(); !slices.Equal(got, []string{atUnit}) {
		t.Fatalf("AC4: a changed run retried after a queue wait is not listed: %v", got)
	}
	if _, err := x.f.DriverWait(atUnit, "unit", "its gate run at unit is paused"); err != nil {
		t.Fatal(err)
	}
	if got := x.state().ApplyBlockers(); len(got) != 0 {
		t.Fatalf("AC4: a paused run is listed as one the apply waits for: %v", got)
	}
}

func TestAC3APendingApplyWaitsForAChangedRunAGateHostReportsInFlight(t *testing.T) {
	x := newProbedFixture(t)
	atUnit := x.presentOn("at unit", "probed")
	x.pass(atUnit, polA)
	x.at(atUnit, "unit")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	limit := 1
	report := func(checking ...string) {
		t.Helper()
		if err := x.f.ReportDriver("satelle", DriverClaim{Host: "gate-a", MaxParallel: &limit, Pending: x.state().Pending.Seq, Checking: checking}); err != nil {
			t.Fatal(err)
		}
	}
	if got := x.state().HostsUnaware([]string{"gate-a"}, x.clock.UnixMilli()); len(got) != 0 {
		t.Fatalf("AC3: a host that never reported is unaware: %v", got)
	}
	if err := x.f.ReportDriver("satelle", DriverClaim{Host: "gate-a", MaxParallel: &limit}); err != nil {
		t.Fatal(err)
	}
	if got := x.state().HostsUnaware([]string{"gate-a"}, x.clock.UnixMilli()); !slices.Equal(got, []string{"gate-a"}) {
		t.Fatalf("AC3: a live gate host that has not reported the pending apply: %v", got)
	}
	report(atUnit)
	s := x.state()
	if got := s.HostsUnaware([]string{"gate-a"}, x.clock.UnixMilli()); len(got) != 0 {
		t.Fatalf("AC3: the gate host reported the pending apply: %v", got)
	}
	if got := s.ApplyWaits(x.clock); !slices.Equal(got, []string{atUnit}) {
		t.Fatalf("AC4: status lists %v", got)
	}
	_, err := x.f.ApplyPending(source(x.proc, tipC, nil))
	if err == nil || errors.Is(err, ErrPendingRefused) || !strings.Contains(err.Error(), atUnit) || x.state().Pending == nil {
		t.Fatalf("AC3: applied while gate host gate-a runs the changed probe of %s: %v", atUnit, err)
	}
	report()
	if rep, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err != nil || rep.Revision != tipC {
		t.Fatalf("AC3: the apply once no changed run is in flight: %+v %v", rep, err)
	}
}

func TestAC4AStoryWaitingOnAnAndonRequestAtAChangedStationIsNotListed(t *testing.T) {
	x := newProbedFixture(t)
	atUnit := x.presentOn("at unit", "probed")
	x.pass(atUnit, polA)
	x.at(atUnit, "unit")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	if err := x.f.update(func(s *State) error {
		s.touch(atUnit)
		s.Items[atUnit].CheckWait = &CheckWait{Gate: "andon", Cause: "an open request", Policy: polA}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := x.state().ApplyBlockers(); len(got) != 0 {
		t.Fatalf("AC4: a story waiting on an andon request is listed as a run the apply waits for: %v", got)
	}
}

func TestAC3ARiskAssessmentDueAtAChangedStartStationIsPausedAndOneElsewhereRuns(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	pend := func(station string) *State {
		t.Helper()
		if err := f.update(func(s *State) error {
			s.Pending = &PendingApply{Revision: revB, Scoped: true, Stations: []string{stationKey("delivery", station)}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return mustState(t, f)
	}
	if s := pend("backlog"); !s.Items[r.ID].AwaitsAssessment() || !s.PendingTouches(s.Items[r.ID]) || s.GateRunAllowed(r.ID) {
		t.Fatalf("AC3: the assessment of %s at the changed start station is not paused: %+v", r.ID, s.Items[r.ID])
	}
	if s := pend("review"); s.PendingTouches(s.Items[r.ID]) || !s.GateRunAllowed(r.ID) {
		t.Fatalf("AC3: the assessment of %s waits for an apply that changes only review", r.ID)
	}
}
