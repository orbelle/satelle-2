package factory

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	polV1   = "5555555555555555555555555555555555555555"
	polV2   = "6666666666666666666666666666666666666666"
	tipR    = "7777777777777777777777777777777777777777"
	baseR   = "8888888888888888888888888888888888888888"
	digestR = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

// reconcileProc is the delivery line of the factory run: code (agent,
// tree) -> unit (checks) -> approval (approval gate) -> done. edit changes
// the stations and gates of a copy.
func reconcileProc(edit func(st map[string]kernel.Station, gates map[string]kernel.Gate)) kernel.Process {
	st := map[string]kernel.Station{
		"code":     {Role: "developer", Agent: "claude", Worktree: true, Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Failure: "code", Rounds: 3, Next: "approval"},
		"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 3, Next: "done"},
		"done":     {Terminal: true},
	}
	gates := map[string]kernel.Gate{
		"unit":    {Kind: "check", Command: "test", Mode: kernel.Enforce},
		"approve": {Kind: "approval", Role: "reviewer", Mode: kernel.Enforce},
	}
	version := 1
	if edit != nil {
		edit(st, gates)
		version = 2
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto",
		Version: version, Start: "code", Stations: st}}}
	proc.Gates = gates
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {Commands: map[string]string{"test": "true", "vet": "true"}}}
	return proc
}

type reconcileFixture struct {
	t     *testing.T
	f     *Factory
	id    string
	v1    kernel.Process
	clock time.Time
}

// newReconcileFixture applies v1 and works one story to approval: claude
// presents at code, code advances ungated, unit's gate passes (taking the
// presentation).
func newReconcileFixture(t *testing.T) *reconcileFixture {
	t.Helper()
	return newReconcileFixtureOn(t, reconcileProc(nil), "unit")
}

// newReconcileFixtureOn is newReconcileFixture under v1, passing checks
// (one gate per check station, in route order) on the way to approval.
func newReconcileFixtureOn(t *testing.T, v1 kernel.Process, checks ...string) *reconcileFixture {
	t.Helper()
	x := &reconcileFixture{t: t, f: ownedLedger(t), v1: v1, clock: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	x.apply(x.v1, polV1)
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "reconcile me"})
	if err != nil {
		t.Fatal(err)
	}
	x.id = r.ID
	it, err := x.f.Claim("claude", Claim{Item: x.id})
	if err != nil {
		t.Fatal(err)
	}
	e := it.Lease.Epoch
	for _, step := range []error{
		x.f.RecordWorktree("claude", x.id, e, "story/"+x.id, baseR),
		x.f.Push("claude", x.id, e, "", tipR),
		x.f.PushConfirmed("claude", x.id, e, tipR),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	if _, err := x.f.Present("claude", x.id, e, tipR); err != nil {
		t.Fatal(err)
	}
	if err := x.f.AdvanceUngated(x.state(), x.id); err != nil {
		t.Fatal(err)
	}
	for _, gate := range checks {
		x.pass(gate)
	}
	if it := x.state().Items[x.id]; it.Station != "approval" {
		t.Fatalf("at %s, not approval", it.Station)
	}
	if _, ok := x.state().ReviewPresentation(x.id); !ok {
		t.Fatal("approval has nothing to review under v1")
	}
	return x
}

func (x *reconcileFixture) apply(proc kernel.Process, rev string) {
	x.t.Helper()
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil }); err != nil {
		x.t.Fatal(err)
	}
}

func (x *reconcileFixture) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

// pass records a passing check gate at the item's (check) station.
func (x *reconcileFixture) pass(gate string) {
	x.t.Helper()
	s := x.state()
	results := []CheckResult{{Gate: gate, Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: tipR, Base: baseR,
		Policy: s.Policy.Revision, GateDigest: digestR, Command: "test", Output: digestR}}
	if err := x.f.RecordChecks(s, x.id, results); err != nil {
		x.t.Fatal(err)
	}
}

func (x *reconcileFixture) prior(rev string) (PolicyDefs, error) {
	if rev == polV1 {
		return DefsOf(polV1, x.v1), nil
	}
	return PolicyDefs{}, errors.New("unknown revision " + rev)
}

func (x *reconcileFixture) plan() (Reconcile, bool) {
	x.t.Helper()
	s := x.state()
	r, ok, err := PlanReconcile(s, x.id, s.Policy.Defs(), x.prior)
	if err != nil {
		x.t.Fatal(err)
	}
	return r, ok
}

func (x *reconcileFixture) events(op string) []Event {
	var out []Event
	for _, e := range x.state().Events {
		if e.Subject == x.id && e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// insertUpdate is the policy of the factory run: update (a rebase
// station) between unit and approval.
func insertUpdate(st map[string]kernel.Station, _ map[string]kernel.Gate) {
	u := st["unit"]
	u.Next = "update"
	st["unit"] = u
	st["update"] = kernel.Station{Action: "rebase", Failure: "code", Rounds: 3, Next: "approval"}
}

// AC1: a policy that inserts update between the presenting station and
// approval routes the story back to update once: wait cleared, no round,
// recorded by satelle with cause policy, and never repeated.
func TestReconcileRoutesBackToAnInsertedStation(t *testing.T) {
	x := newReconcileFixture(t)
	before := x.state()
	x.apply(reconcileProc(insertUpdate), polV2)
	if _, err := x.f.DriverWait(x.id, "approval", "a judge station reviews a presentation; nothing current was presented for review"); err != nil {
		t.Fatal(err)
	}
	if _, ok := x.state().ReviewPresentation(x.id); ok {
		t.Fatal("approval reviews a presentation made under v1")
	}
	r, ok := x.plan()
	if !ok || r.To != "update" || r.Previous != polV1 || r.Policy != polV2 || !strings.Contains(r.Reason, "inserted station update") {
		t.Fatalf("plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(before, r); !errors.Is(err, errChanged) {
		t.Fatalf("a reconcile against a snapshot before the apply: %v", err)
	}
	s := x.state()
	if err := x.f.RecordReconcile(s, r); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[x.id]
	if it.Station != "update" || it.CheckWait != nil || len(it.Rejections) != 0 || it.Git.Presented != nil {
		t.Fatalf("after the route-back: %+v", it)
	}
	returns := x.events(OpReturn)
	if len(returns) != 1 || returns[0].Actor != "satelle" || returns[0].Station != "update" {
		t.Fatalf("returns: %+v", returns)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ev); err != nil || ev["cause"] != CausePolicy || ev["round"] != float64(0) ||
		ev["from"] != "approval" || ev["to"] != "update" || ev["policy"] != polV2 || ev["previous"] != polV1 {
		t.Fatalf("return evidence: %v %v", ev, err)
	}
	if err := x.f.RecordReconcile(s, r); !errors.Is(err, errChanged) {
		t.Fatalf("the route-back was recorded twice: %v", err)
	}
	if _, ok := x.plan(); ok {
		t.Fatal("a reconcile is planned for an item no longer at a judge station")
	}
}

func TestTransitionsAC6AReconcileCarriesOnlyThePriorPolicyAsApplied(t *testing.T) {
	x := newReconcileFixture(t)
	x.apply(reconcileProc(insertUpdate), polV2)
	if _, err := x.f.DriverWait(x.id, "approval", "a judge station reviews a presentation; nothing current was presented for review"); err != nil {
		t.Fatal(err)
	}
	r, ok := x.plan()
	if !ok || r.To != "update" || r.Prior == nil {
		t.Fatalf("plan %+v %v", r, ok)
	}
	other := DefsOf(polV2, x.v1)
	steered := DefsOf(polV1, reconcileProc(insertUpdate))
	for name, prior := range map[string]*PolicyDefs{
		"missing":    nil,
		"mismatched": &other,
		"tampered":   &steered,
	} {
		given := r
		given.Prior = prior
		s := x.state()
		before := s.Items[x.id]
		if err := x.f.RecordReconcile(s, given); !errors.Is(err, ErrPriorPolicy) {
			t.Fatalf("a %s prior policy: %v", name, err)
		}
		if after := x.state().Items[x.id]; !SameItem(before, after) || len(x.events(OpReturn)) != 0 || len(x.events(OpPresent)) != 1 {
			t.Fatalf("a %s prior policy changed the item: %+v", name, after)
		}
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[x.id]; it.Station != "update" {
		t.Fatalf("the applied prior policy routed the item to %s", it.Station)
	}
}

// AC1: once routed back for a presentation under a policy, the same item
// back at the judge station with the same stale presentation is
// re-presented, never routed back again.
func TestReconcileRouteBackIsOnceOnly(t *testing.T) {
	x := newReconcileFixture(t)
	x.apply(reconcileProc(insertUpdate), polV2)
	r, _ := x.plan()
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	// A view of the item back at approval with the same stale
	// presentation (a station on the way that neither presents nor
	// re-presents, such as a wait).
	s := x.state()
	it := s.Items[x.id]
	it.Station = "approval"
	view := &State{Items: map[string]*Item{x.id: it}, Events: s.Events, Policy: s.Policy}
	again, ok, err := PlanReconcile(view, x.id, s.Policy.Defs(), x.prior)
	if err != nil || !ok || again.To != "" || !strings.Contains(again.Reason, "routed back once already") {
		t.Fatalf("second plan %+v %v %v", again, ok, err)
	}
}

// AC2: a policy that changes nothing between the presenting station and
// approval re-presents the confirmed tip and base under it, once, by
// satelle at the item's epoch, with no round; the approval reviews it.
// AC3: a review in flight when the policy changed commits nothing, and the
// reconcile then binds the item to the new policy.
func TestReconcileRepresentsWhenNothingOnTheWayChanged(t *testing.T) {
	x := newReconcileFixture(t)
	reviewing := x.state()
	p, _ := reviewing.ReviewPresentation(x.id)
	x.apply(reconcileProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
		a := st["approval"]
		a.Rounds = 4
		st["approval"] = a
	}), polV2)
	results := []CheckResult{{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass", Revision: tipR, Base: baseR,
		Policy: polV1, GateDigest: digestR, Output: digestR, Presented: p.Seq}}
	if err := x.f.RecordReviews(reviewing, x.id, results); !errors.Is(err, errChanged) {
		t.Fatalf("AC3: a review of the v1 presentation after the apply: %v", err)
	}
	r, ok := x.plan()
	if !ok || r.To != "" || r.Revision != tipR || r.Base != baseR || r.Presented != p.Seq {
		t.Fatalf("plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	it := s.Items[x.id]
	got, ok := s.ReviewPresentation(x.id)
	if !ok || got.Policy != polV2 || got.Revision != tipR || got.Base != baseR || got.By != "satelle" || got.Epoch != it.Epoch {
		t.Fatalf("review presentation %+v %v", got, ok)
	}
	if it.Station != "approval" || len(it.Rejections) != 0 || it.CheckWait != nil {
		t.Fatalf("after the re-presentation: %+v", it)
	}
	if _, ok := x.plan(); ok {
		t.Fatal("a current presentation is reconciled again")
	}
	if presents := x.events(OpPresent); len(presents) != 2 || presents[1].Actor != "satelle" {
		t.Fatalf("presents: %+v", presents)
	}
}

// AC1, AC4: a changed gate definition at unit routes the story back to
// unit; once unit's gate passes under the new policy, the story reaches
// approval with a presentation bound to it, which approval reviews.
func TestReconcileRouteBackToACheckStationRepresentsOnPass(t *testing.T) {
	x := newReconcileFixture(t)
	x.apply(reconcileProc(func(_ map[string]kernel.Station, gates map[string]kernel.Gate) {
		g := gates["unit"]
		g.Timeout = "6m"
		gates["unit"] = g
	}), polV2)
	r, ok := x.plan()
	if !ok || r.To != "unit" || !strings.Contains(r.Reason, "definition of gate unit") {
		t.Fatalf("plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	x.pass("unit")
	s := x.state()
	if it := s.Items[x.id]; it.Station != "approval" || len(it.Rejections) != 0 {
		t.Fatalf("after unit: %+v", it)
	}
	got, ok := s.ReviewPresentation(x.id)
	if !ok || got.Policy != polV2 || got.Station != "unit" || got.By != "satelle" {
		t.Fatalf("AC4: review presentation %+v %v", got, ok)
	}
	if _, ok := x.plan(); ok {
		t.Fatal("reconciled again after unit re-presented")
	}
}

// AC1: a mode or action change of a station on the way counts; a change
// at or after the judge station does not.
func TestReconcileComparesModeAndAction(t *testing.T) {
	was := DefsOf(polV1, reconcileProc(nil))
	for name, c := range map[string]struct {
		edit func(map[string]kernel.Station, map[string]kernel.Gate)
		to   string
	}{
		"mode": {func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
			u := st["unit"]
			u.Mode = kernel.Enforce
			st["unit"] = u
		}, "unit"},
		"action": {func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
			u := st["unit"]
			u.Action = "rebase"
			st["unit"] = u
		}, "unit"},
		"gates": {func(st map[string]kernel.Station, g map[string]kernel.Gate) {
			u := st["unit"]
			u.Gates = []string{"unit", "vet"}
			st["unit"] = u
			g["vet"] = kernel.Gate{Kind: "check", Command: "vet"}
		}, "unit"},
		"later": {func(st map[string]kernel.Station, g map[string]kernel.Gate) {
			a := st["approval"]
			a.Mode = kernel.Observe
			st["approval"] = a
		}, ""},
	} {
		now := DefsOf(polV2, reconcileProc(c.edit))
		if to, why := changedOnTheWay(was, now, "delivery", "code", "approval"); to != c.to {
			t.Errorf("%s: route back to %q (%s), want %q", name, to, why, c.to)
		}
	}
	// A presenting station the new route no longer has starts the way
	// after the last agent station.
	now := DefsOf(polV2, reconcileProc(insertUpdate))
	if to, _ := changedOnTheWay(was, now, "delivery", "gone", "approval"); to != "update" {
		t.Errorf("unknown presenting station: %q", to)
	}
}

// AC5: the preview lists the route-back the driver would make after the
// candidate is applied, and an unreadable earlier policy is an error.
func TestPreviewReconcileListsRouteBacksAndRepresentations(t *testing.T) {
	x := newReconcileFixture(t)
	s := x.state()
	plan, err := PreviewReconcile(s, DefsOf(polV2, reconcileProc(insertUpdate)), nil, x.prior)
	if err != nil || len(plan) != 1 || plan[0].Item != x.id || plan[0].Station != "approval" || plan[0].To != "update" {
		t.Fatalf("preview %+v %v", plan, err)
	}
	plan, err = PreviewReconcile(s, DefsOf(polV2, reconcileProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
		d := st["done"]
		d.Role = "x"
		st["done"] = d
	})), nil, x.prior)
	if err != nil || len(plan) != 1 || plan[0].To != "" {
		t.Fatalf("re-presentation preview %+v %v", plan, err)
	}
	if plan, err := PreviewReconcile(s, DefsOf(polV1, x.v1), nil, x.prior); err != nil || len(plan) != 0 {
		t.Fatalf("the applied policy previews %+v %v", plan, err)
	}
	if _, err := PreviewReconcile(s, DefsOf(polV2, reconcileProc(insertUpdate)), nil, func(string) (PolicyDefs, error) {
		return PolicyDefs{}, errors.New("gone")
	}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("unreadable earlier policy: %v", err)
	}
	// A migration moves the item first.
	moved, err := PreviewReconcile(s, DefsOf(polV2, reconcileProc(insertUpdate)), []Migration{{Item: x.id, Workflow: "delivery", From: "approval", To: "unit"}}, x.prior)
	if err != nil || len(moved) != 0 {
		t.Fatalf("a migrated item off the judge station previews %+v %v", moved, err)
	}
}

// AC6: satelle return is an owner's act on an active, unleased, unheld
// item, to an earlier station, with a reason; it clears the wait and
// presentation and records item.return with round 0.
func TestOwnerReturnsAnItemToAnEarlierStation(t *testing.T) {
	x := newReconcileFixture(t)
	if err := x.f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.DriverWait(x.id, "approval", "nothing current"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ actor, why, want string }{
		{"claude", "x", "lacks role orchestrator"},
		{"alice", "x", "lacks role orchestrator"},
		{"bob", " ", "names why"},
	} {
		if err := x.f.Return(c.actor, x.id, c.why); !errors.Is(err, ErrReturn) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	rejections := maps.Clone(x.state().Items[x.id].Rejections)
	if err := x.f.Return("bob", x.id, "policy 96c78b8 stranded it"); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[x.id]
	if it.Station != "code" || it.CheckWait != nil || it.Git.Presented != nil || !maps.Equal(it.Rejections, rejections) {
		t.Fatalf("after return: %+v", it)
	}
	returns := x.events(OpReturn)
	var ev map[string]any
	if len(returns) != 1 || returns[0].Actor != "bob" || json.Unmarshal([]byte(returns[0].Evidence), &ev) != nil ||
		ev["from"] != "approval" || ev["to"] != "code" || ev["why"] != "policy 96c78b8 stranded it" || ev["round"] != float64(0) {
		t.Fatalf("returns: %+v", returns)
	}
}

// AC6: a live lease refuses a return; once it has expired the return
// fences it (the epoch advances).
func TestOwnerReturnRefusesALiveLease(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 2, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "docs"},
			"docs": {Role: "developer", Agent: "claude", Worktree: true, Failure: "code", Rounds: 1, Next: "done"},
			"done": {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polV2, nil }); err != nil {
		t.Fatal(err)
	}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	for _, step := range []error{x.f.RecordWorktree("claude", id, e, "story/"+id, baseR), x.f.Push("claude", id, e, "", tipR), x.f.PushConfirmed("claude", id, e, tipR)} {
		if step != nil {
			t.Fatal(step)
		}
	}
	if _, err := x.f.Present("claude", id, e, tipR); err != nil {
		t.Fatal(err)
	}
	if err := x.f.AdvanceUngated(x.state(), id); err != nil {
		t.Fatal(err)
	}
	b, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.Return("bob", id, "redo"); !errors.Is(err, ErrReturn) || !strings.Contains(err.Error(), "live lease") {
		t.Fatalf("returned under a live lease: %v", err)
	}
	x.clock = x.clock.Add(time.Hour)
	if err := x.f.Return("bob", id, "redo"); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[id]
	if it.Station != "code" || it.Lease != nil || it.Epoch != b.Lease.Epoch+1 {
		t.Fatalf("after return: %+v", it)
	}
}

// AC2, AC4: only a presentation that ReviewPresentation would accept but
// for its policy is reconciled. A stale-policy presentation beside a newer
// unpresented push, or one made at an epoch since fenced, is never turned
// into a reviewable presentation: no plan, no re-presentation at a check
// station, and RecordReconcile refuses a plan made before the change.
func TestReconcileNeverPromotesAnUnpresentedTip(t *testing.T) {
	for name, change := range map[string]func(it *Item){
		"newer push":   func(it *Item) { it.Git.Pushed = baseR },
		"other base":   func(it *Item) { it.Git.Base = tipR },
		"fenced epoch": func(it *Item) { it.Epoch++ },
	} {
		t.Run(name, func(t *testing.T) {
			x := newReconcileFixture(t)
			x.apply(reconcileProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
				a := st["approval"]
				a.Rounds = 4
				st["approval"] = a
			}), polV2)
			r, ok := x.plan()
			if !ok || r.To != "" {
				t.Fatalf("before the change: plan %+v %v", r, ok)
			}
			before := x.state()
			if err := x.f.update(func(s *State) error { s.touch(x.id); change(s.Items[x.id]); return nil }); err != nil {
				t.Fatal(err)
			}
			s := x.state()
			if _, ok := s.StalePresentation(x.id); ok {
				t.Error("StalePresentation reports a presentation that is not of the current tip at the current epoch")
			}
			if got, ok := x.plan(); ok {
				t.Errorf("planned %+v", got)
			}
			if err := x.f.RecordReconcile(before, r); !errors.Is(err, errChanged) {
				t.Errorf("RecordReconcile of the earlier plan: %v", err)
			}
			if err := x.f.RecordReconcile(s, r); !errors.Is(err, errChanged) {
				t.Errorf("RecordReconcile against the changed item: %v", err)
			}
			if _, ok := x.state().ReviewPresentation(x.id); ok {
				t.Error("an unpresented revision became reviewable")
			}
			if n := len(x.events(OpPresent)); n != 1 {
				t.Errorf("%d presents recorded", n)
			}
		})
	}
}

// AC1, AC5: a station that stood after the judge station under the
// earlier policy and that the new one moves, unchanged, onto the way from
// the presenting station to the judge station was never passed by the
// item: it is routed back there, not re-presented.
func TestReconcileRoutesBackToAStationMovedOntoTheWay(t *testing.T) {
	lintAfter := func(st map[string]kernel.Station, g map[string]kernel.Gate) {
		a := st["approval"]
		a.Next = "lint"
		st["approval"] = a
		st["lint"] = kernel.Station{Gates: []string{"lint"}, Failure: "code", Rounds: 3, Next: "done"}
		g["lint"] = kernel.Gate{Kind: "check", Command: "vet", Mode: kernel.Enforce}
	}
	lintBefore := func(st map[string]kernel.Station, g map[string]kernel.Gate) {
		u := st["unit"]
		u.Next = "lint"
		st["unit"] = u
		st["lint"] = kernel.Station{Gates: []string{"lint"}, Failure: "code", Rounds: 3, Next: "approval"}
		g["lint"] = kernel.Gate{Kind: "check", Command: "vet", Mode: kernel.Enforce}
	}
	was := DefsOf(polV1, reconcileProc(lintAfter))
	now := DefsOf(polV2, reconcileProc(lintBefore))
	to, why := changedOnTheWay(was, now, "delivery", "code", "approval")
	if to != "lint" || !strings.Contains(why, "moved station lint onto the way") {
		t.Fatalf("route back to %q (%s), want lint", to, why)
	}
	// Unchanged and already on the way: nothing to route back to.
	if to, why := changedOnTheWay(now, DefsOf(polV2, reconcileProc(lintBefore)), "delivery", "code", "approval"); to != "" {
		t.Fatalf("an unchanged way routes back to %q (%s)", to, why)
	}
	// A station that stood before the presenting station under the earlier
	// policy and now follows it was not passed after the presentation.
	unitFirst := DefsOf(polV1, reconcileProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
		st["unit"] = kernel.Station{Gates: []string{"unit"}, Failure: "code", Rounds: 3, Next: "code"}
		c := st["code"]
		c.Next = "approval"
		st["code"] = c
	}))
	f := unitFirst.Workflows["delivery"]
	f.Start = "unit"
	unitFirst.Workflows = map[string]kernel.Flow{"delivery": f}
	if to, _ := changedOnTheWay(unitFirst, DefsOf(polV2, reconcileProc(nil)), "delivery", "code", "approval"); to != "unit" {
		t.Fatalf("a station moved from before the presenting station: route back to %q, want unit", to)
	}
}

const polV3 = "9999999999999999999999999999999999999999"

// timeoutGate is a policy edit that changes gate's definition (its timeout).
func timeoutGate(gate, timeout string) func(map[string]kernel.Station, map[string]kernel.Gate) {
	return func(_ map[string]kernel.Station, gates map[string]kernel.Gate) {
		g := gates[gate]
		g.Timeout = timeout
		gates[gate] = g
	}
}

// AC1 (follow-up of sto_375bc707): a check station that re-presents a
// stale presentation (checks.go) records the presenting station whose work
// it re-presents, not itself. A later policy that changes that same check
// station routes the item back to it instead of re-presenting it.
func TestReconcileRepresentedAtACheckStationStillSeesThatStationChange(t *testing.T) {
	x := newReconcileFixture(t)
	v2 := reconcileProc(timeoutGate("unit", "6m"))
	x.apply(v2, polV2)
	r, ok := x.plan()
	if !ok || r.To != "unit" {
		t.Fatalf("v2 plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	x.pass("unit")
	s := x.state()
	presents := x.events(OpPresent)
	last := presents[len(presents)-1]
	if last.Actor != "satelle" || last.Station != "unit" {
		t.Fatalf("unit did not re-present: %+v", last)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(last.Evidence), &ev); err != nil || ev["presenting"] != "code" {
		t.Fatalf("AC1: the re-presentation at unit does not carry the presenting station code: %v %v", ev, err)
	}
	if p, ok := s.LastPresentation(x.id); !ok || p.Station != "code" || p.Policy != polV2 {
		t.Fatalf("AC1: last presentation %+v %v", p, ok)
	}
	if got, ok := s.ReviewPresentation(x.id); !ok || got.Station != "unit" {
		t.Fatalf("approval reviews %+v %v", got, ok)
	}

	x.apply(reconcileProc(timeoutGate("unit", "7m")), polV3)
	s = x.state()
	prior := func(rev string) (PolicyDefs, error) {
		switch rev {
		case polV1:
			return DefsOf(polV1, x.v1), nil
		case polV2:
			return DefsOf(polV2, v2), nil
		}
		return PolicyDefs{}, errors.New("unknown revision " + rev)
	}
	again, ok, err := PlanReconcile(s, x.id, s.Policy.Defs(), prior)
	if err != nil || !ok || again.To != "unit" || again.Previous != polV2 || !strings.Contains(again.Reason, "definition of gate unit") {
		t.Fatalf("AC1: v3 changed unit after unit re-presented under v2; plan %+v %v %v", again, ok, err)
	}
	if err := x.f.RecordReconcile(s, again); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[x.id]; it.Station != "unit" {
		t.Fatalf("AC1: routed to %s, not back to unit", it.Station)
	}
}

// AC1 (follow-up of sto_375bc707): after a check station re-presents, a
// later policy that changes an earlier check station on the route (lint,
// before the re-presenting unit) routes the item back to that station.
func TestReconcileRepresentedAtACheckStationStillSeesAnEarlierStationChange(t *testing.T) {
	withLint := func(edit func(map[string]kernel.Station, map[string]kernel.Gate)) kernel.Process {
		return reconcileProc(func(st map[string]kernel.Station, gates map[string]kernel.Gate) {
			c := st["code"]
			c.Next = "lint"
			st["code"] = c
			st["lint"] = kernel.Station{Gates: []string{"lint"}, Failure: "code", Rounds: 3, Next: "unit"}
			gates["lint"] = kernel.Gate{Kind: "check", Command: "vet", Mode: kernel.Enforce}
			if edit != nil {
				edit(st, gates)
			}
		})
	}
	v1, v2 := withLint(nil), withLint(timeoutGate("unit", "6m"))
	x := newReconcileFixtureOn(t, v1, "lint", "unit")
	x.apply(v2, polV2)
	r, ok := x.plan()
	if !ok || r.To != "unit" {
		t.Fatalf("v2 plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	x.pass("unit")
	if p, ok := x.state().LastPresentation(x.id); !ok || p.Station != "code" || p.Policy != polV2 || p.By != "satelle" {
		t.Fatalf("AC1: last presentation %+v %v", p, ok)
	}

	x.apply(withLint(func(st map[string]kernel.Station, gates map[string]kernel.Gate) {
		timeoutGate("unit", "6m")(st, gates)
		timeoutGate("lint", "9m")(st, gates)
	}), polV3)
	s := x.state()
	prior := func(rev string) (PolicyDefs, error) {
		switch rev {
		case polV1:
			return DefsOf(polV1, v1), nil
		case polV2:
			return DefsOf(polV2, v2), nil
		}
		return PolicyDefs{}, errors.New("unknown revision " + rev)
	}
	again, ok, err := PlanReconcile(s, x.id, s.Policy.Defs(), prior)
	if err != nil || !ok || again.To != "lint" || !strings.Contains(again.Reason, "definition of gate lint") {
		t.Fatalf("AC1: v3 changed lint before the re-presenting unit; plan %+v %v %v", again, ok, err)
	}
}

func TestAC1PreviewReconcileOnAReducedHistoryPlansAsOnTheFullChain(t *testing.T) {
	x := newReconcileFixture(t)
	s := x.state()
	defs := DefsOf(polV2, reconcileProc(insertUpdate))
	full, err := PreviewReconcile(s, defs, nil, x.prior)
	if err != nil || len(full) != 1 {
		t.Fatalf("AC1: full preview %+v %v", full, err)
	}
	reduced, err := PreviewReconcile(Reduce(s), defs, nil, x.prior)
	if err != nil || !reflect.DeepEqual(reduced, full) {
		t.Fatalf("AC1: reduced preview %+v %v, full %+v", reduced, err, full)
	}
}
