package factory

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// Post-apply reconciliation of stale presentations (sto_2a2c93d8) and the
// owner's satelle return.

const (
	recBase = "1000000000000000000000000000000000000000"
	recTip  = "2000000000000000000000000000000000000000"
)

// reviewFlow is code -> unit (check) -> approval (approval gate) ->
// approved -> done: the route a story presents on at code and is reviewed
// on at approval after unit took its presentation.
func reviewFlow(version int) kernel.Flow {
	return kernel.Flow{
		Name: "delivery", Kind: StoryKind, Prefix: "sto", Version: version, Start: "code",
		Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Agent: "claude", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "unit"},
			"unit":     {Gates: []string{"unit"}, Failure: "code", Rounds: 3, Next: "approval"},
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 3, Next: "approved"},
			"approved": {Wait: "candidate", Next: "done"},
			"done":     {Terminal: true},
		},
	}
}

func reviewProcess(flow kernel.Flow) kernel.Process {
	p := process(flow)
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"unit": "true"}}}
	p.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}, "unit": {Kind: "check", Command: "unit"}}
	return p
}

// withUpdate inserts update = { action = "rebase" } between unit and
// approval, as policy 1f7609e did in the factory run.
func withUpdate(p kernel.Process) kernel.Process {
	flow := p.Workflows["delivery"]
	flow.Version++
	flow.Stations = maps.Clone(flow.Stations)
	unit := flow.Stations["unit"]
	unit.Next = "update"
	flow.Stations["unit"] = unit
	flow.Stations["update"] = kernel.Station{Action: "rebase", Failure: "code", Rounds: 2, Next: "approval"}
	p.Workflows = map[string]kernel.Flow{"delivery": flow}
	return p
}

// atApproval applies reviewFlow under revA and brings a story presented at
// code through unit's passing check to approval, where it waits on its
// review with a CheckWait (an unavailable reviewer).
func atApproval(t *testing.T) (*Factory, string, kernel.Process) {
	t.Helper()
	f := ownedLedger(t)
	for name, role := range map[string]string{"claude": "developer", "gemini": "reviewer", "dev": "developer"} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{role}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	p := reviewProcess(reviewFlow(1))
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := f.NewStory("bob", StoryFile{Title: "review me"})
	if err != nil {
		t.Fatal(err)
	}
	id := story.ID
	claimed, err := f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := claimed.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("claude", id, n, "story/"+id, recBase) },
		func() error { return f.Push("claude", id, n, "", recTip) },
		func() error { return f.PushConfirmed("claude", id, n, recTip) },
		func() error { _, err := f.Present("claude", id, n, recTip); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.AdvanceUngated(snap(t, f), id); err != nil {
		t.Fatal(err)
	}
	passUnit(t, f, id, revA)
	wait := approvalResult(t, f, snap(t, f), id, "wait")
	if err := f.RecordReviews(snap(t, f), id, wait); err != nil {
		t.Fatal(err)
	}
	it := snap(t, f).Items[id]
	if it.Station != "approval" || it.CheckWait == nil || it.Git.Presented != nil {
		t.Fatalf("story at %s, wait %+v, presented %+v", it.Station, it.CheckWait, it.Git.Presented)
	}
	return f, id, p
}

// passUnit records unit's passing check of the recorded tip under policy.
func passUnit(t *testing.T, f *Factory, id, policy string) {
	t.Helper()
	sum, _ := f.PutBlob([]byte("ok"))
	if err := f.RecordChecks(snap(t, f), id, []CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "pass",
		Revision: recTip, Base: recBase, Policy: policy, GateDigest: sum, Output: sum}}); err != nil {
		t.Fatal(err)
	}
}

// approvalResult is the approval gate's result (pass or wait) on the
// story's current review presentation.
func approvalResult(t *testing.T, f *Factory, s *State, id, result string) []CheckResult {
	t.Helper()
	pres, ok := s.ReviewPresentation(id)
	if !ok {
		t.Fatalf("%s has no review presentation", id)
	}
	sum, _ := f.PutBlob([]byte("APPROVED"))
	return []CheckResult{{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: result,
		Revision: recTip, Base: recBase, Policy: s.Policy.Revision, GateDigest: sum, Output: sum, Presented: pres.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s-" + result, Prompt: sum, Context: sum, Output: sum, Result: result}}}}
}

func apply(t *testing.T, f *Factory, p kernel.Process, rev string) {
	t.Helper()
	if _, err := f.ApplyPolicy("bob", "", source(p, rev, nil)); err != nil {
		t.Fatal(err)
	}
}

func eventsOf(s *State, id, op string) []Event {
	var out []Event
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

// reconcile plans and records the driver's settlement from the current
// state, with the policy the presentation was made under (old).
func reconcile(t *testing.T, f *Factory, id string, old *PolicyView) (*State, Reconcile) {
	t.Helper()
	s := snap(t, f)
	p, ok := s.StalePresentation(id)
	if !ok {
		t.Fatalf("%s has no stale presentation", id)
	}
	r := PlanReconcile(s.Items[id], p, old, s.Policy.View())
	if err := f.ReconcilePresentation(s, r); err != nil {
		t.Fatal(err)
	}
	// AC1: the settlement is recorded once; the same read again is stale.
	if err := f.ReconcilePresentation(s, r); !errors.Is(err, errChanged) {
		t.Fatalf("a second reconciliation from the same read: %v", err)
	}
	return s, r
}

// AC1: a policy that inserts update (action = "rebase") between unit and
// approval after unit took the presentation routes the story back to
// update: once, round 0, no person, its stale CheckWait cleared.
func TestReconcileRoutesBackToAnInsertedStation(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	apply(t, f, withUpdate(p), revB)
	s := snap(t, f)
	if _, ok := s.ReviewPresentation(id); ok {
		t.Fatal("a presentation of revA still passes for review under revB")
	}
	if pres, ok := s.StalePresentation(id); !ok || pres.Policy != revA || pres.Station != "code" {
		t.Fatalf("stale presentation %+v (%v)", pres, ok)
	}
	_, r := reconcile(t, f, id, &old)
	if r.To != "update" || !strings.Contains(r.Why, "inserted station update") {
		t.Fatalf("plan %+v", r)
	}
	s = snap(t, f)
	it := s.Items[id]
	if it.Station != "update" || it.CheckWait != nil || len(it.Rejections) != 0 || it.Hold != nil || it.Lease != nil {
		t.Fatalf("after reconcile: %+v", it)
	}
	returns := eventsOf(s, id, OpReturn)
	if len(returns) != 1 || returns[0].Actor != "satelle" || returns[0].ActorKind == "person" {
		t.Fatalf("returns %+v", returns)
	}
	var ev struct {
		From, To, Cause, Why string
		Round                int
	}
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ev); err != nil || ev.From != "approval" || ev.To != "update" ||
		ev.Cause != "policy" || ev.Round != 0 || ev.Why == "" {
		t.Fatalf("return evidence %s", returns[0].Evidence)
	}
	// The rebase station presents under revB, and the review accepts it.
	before := snap(t, f)
	if err := f.RecordRebase(before, id, Rebase{Station: "update", From: recTip, Main: recBase, Revision: recTip, Base: recBase}); err != nil {
		t.Fatal(err)
	}
	s = snap(t, f)
	if it := s.Items[id]; it.Station != "approval" {
		t.Fatalf("after rebase at %s", it.Station)
	}
	if pres, ok := s.ReviewPresentation(id); !ok || pres.Policy != revB {
		t.Fatalf("review presentation after rebase %+v (%v)", pres, ok)
	}
	if _, ok := s.StalePresentation(id); ok {
		t.Fatal("still stale after the rebase presented")
	}
}

// AC2: a policy that changes no station between the presenting station
// and the judge station re-presents the recorded tip and base under the
// new policy (satelle, the item's epoch, no round), and the review proceeds.
func TestReconcileRepresentsWhenNothingEarlierChanged(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	next := reviewProcess(reviewFlow(2))
	flow := next.Workflows["delivery"]
	approval := flow.Stations["approval"]
	approval.Rounds = 5 // the judge station itself changes: its review runs under revB anyway
	flow.Stations["approval"] = approval
	next.Workflows["delivery"] = flow
	apply(t, f, next, revB)
	_, r := reconcile(t, f, id, &old)
	if r.To != "" || !strings.Contains(r.Why, "changed no station") {
		t.Fatalf("plan %+v", r)
	}
	s := snap(t, f)
	it := s.Items[id]
	if it.Station != "approval" || it.CheckWait != nil || len(it.Rejections) != 0 || len(eventsOf(s, id, OpReturn)) != 0 {
		t.Fatalf("after re-presentation: %+v", it)
	}
	pres, ok := s.ReviewPresentation(id)
	if !ok || pres.Policy != revB || pres.Revision != recTip || pres.Base != recBase || pres.By != "satelle" || pres.Epoch != it.Epoch {
		t.Fatalf("review presentation %+v (%v)", pres, ok)
	}
	if err := f.RecordReviews(s, id, approvalResult(t, f, s, id, "pass")); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Station != "approved" || it.ApprovedBy != "gemini" {
		t.Fatalf("after the review: %+v", it)
	}
}

// AC3: a review in flight when the policy is applied records nothing
// (errChanged); the item is then reconciled, not stranded.
func TestReconcileAfterAReviewInFlight(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	reviewing := snap(t, f)
	pass := approvalResult(t, f, reviewing, id, "pass")
	apply(t, f, withUpdate(p), revB)
	if err := f.RecordReviews(reviewing, id, pass); !errors.Is(err, errChanged) {
		t.Fatalf("a review of the revA presentation was recorded under revB: %v", err)
	}
	if _, r := reconcile(t, f, id, &old); r.To != "update" {
		t.Fatalf("plan %+v", r)
	}
}

// AC4: routed back to a check-only station whose gate definition changed,
// its passing check under the new policy carries the story on presented
// under it, so its review accepts the presentation.
func TestReconcileThroughAChangedCheckStation(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	next := reviewProcess(reviewFlow(2))
	next.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Timeout: "9m"}
	apply(t, f, next, revB)
	_, r := reconcile(t, f, id, &old)
	if r.To != "unit" || !strings.Contains(r.Why, "definition of gate unit") {
		t.Fatalf("plan %+v", r)
	}
	passUnit(t, f, id, revB)
	s := snap(t, f)
	if it := s.Items[id]; it.Station != "approval" || len(it.Rejections) != 0 {
		t.Fatalf("after unit: %+v", it)
	}
	// The presentation keeps the station that made it (code), so unit stays
	// between it and approval for the next policy's comparison.
	pres, ok := s.ReviewPresentation(id)
	if !ok || pres.Policy != revB || pres.Station != "code" || pres.By != "satelle" {
		t.Fatalf("review presentation %+v (%v)", pres, ok)
	}
	if err := f.RecordReviews(s, id, approvalResult(t, f, s, id, "pass")); err != nil {
		t.Fatal(err)
	}
	if it := snap(t, f).Items[id]; it.Station != "approved" {
		t.Fatalf("after the review at %s", it.Station)
	}
}

// AC1, AC4, AC5 (cold-review rework): after a check station re-presented a
// story under revB, a further policy that changes that same check station
// routes the story back to it again, in the preview and in the driver's
// plan, instead of re-presenting it past the change.
func TestReconcileAgainAfterACheckedRepresentation(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	next := reviewProcess(reviewFlow(2))
	next.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Timeout: "9m"}
	apply(t, f, next, revB)
	if _, r := reconcile(t, f, id, &old); r.To != "unit" {
		t.Fatalf("plan %+v", r)
	}
	passUnit(t, f, id, revB)
	s := snap(t, f)
	if it := s.Items[id]; it.Station != "approval" {
		t.Fatalf("after unit at %s", it.Station)
	}
	// revC changes unit's gate again.
	third := reviewProcess(reviewFlow(3))
	third.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Timeout: "12m"}
	preview := PreviewReconciles(s, third, revC, nil)
	if len(preview) != 1 || preview[0].To != "unit" || preview[0].At != "code" || !strings.Contains(preview[0].Why, "definition of gate unit") {
		t.Fatalf("preview %+v", preview)
	}
	revBView := ProcessView(revB, next)
	apply(t, f, third, revC)
	_, r := reconcile(t, f, id, &revBView)
	if r.To != "unit" || r.Presented != revB {
		t.Fatalf("plan after revC %+v", r)
	}
	if it := snap(t, f).Items[id]; it.Station != "unit" || len(it.Rejections) != 0 {
		t.Fatalf("after the second reconcile: %+v", it)
	}
}

// AC2 (cold-review rework): a re-presentation by reconciliation keeps the
// presenting station too, so a later change of unit is still found.
func TestRepresentationKeepsThePresentingStation(t *testing.T) {
	f, id, p := atApproval(t)
	old := ProcessView(revA, p)
	next := reviewProcess(reviewFlow(2))
	apply(t, f, next, revB)
	if _, r := reconcile(t, f, id, &old); r.To != "" {
		t.Fatalf("plan %+v", r)
	}
	s := snap(t, f)
	if pres, ok := s.ReviewPresentation(id); !ok || pres.Station != "code" || pres.Policy != revB {
		t.Fatalf("re-presentation %+v (%v)", pres, ok)
	}
	third := reviewProcess(reviewFlow(3))
	third.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Timeout: "12m"}
	if got := PreviewReconciles(s, third, revC, nil); len(got) != 1 || got[0].To != "unit" {
		t.Fatalf("preview %+v", got)
	}
}

// AC5 (cold-review rework): a candidate whose [migrate.from.N] map moves
// a story onto a judge station is previewed from the station the story
// stands at after the move.
func TestPreviewReconcilesAfterAMigration(t *testing.T) {
	f, id, p := atApproval(t)
	renamed := func(insertUpdate bool) kernel.Process {
		next := reviewProcess(reviewFlow(2))
		if insertUpdate {
			next = withUpdate(reviewProcess(reviewFlow(1)))
		}
		flow := next.Workflows["delivery"]
		flow.Stations = maps.Clone(flow.Stations)
		review := flow.Stations["approval"]
		delete(flow.Stations, "approval")
		flow.Stations["review"] = review
		for name, st := range flow.Stations {
			if st.Next == "approval" {
				st.Next = "review"
				flow.Stations[name] = st
			}
		}
		flow.Migrate = kernel.Migration{From: map[string]struct{ Stations map[string]string }{
			"1": {Stations: map[string]string{"approval": "review"}}}}
		next.Workflows = map[string]kernel.Flow{"delivery": flow}
		return next
	}
	s := snap(t, f)
	if moves, err := PreviewMigrations(s, renamed(true), revB); err != nil || len(moves) != 1 || moves[0].To != "review" {
		t.Fatalf("migrations %+v: %v", moves, err)
	}
	got := PreviewReconciles(s, renamed(true), revB, nil)
	if len(got) != 1 || got[0].Item != id || got[0].Station != "review" || got[0].To != "update" {
		t.Fatalf("preview of a migrated route-back %+v", got)
	}
	got = PreviewReconciles(s, renamed(false), revB, nil)
	if len(got) != 1 || got[0].Station != "review" || got[0].To != "" {
		t.Fatalf("preview of a migrated re-presentation %+v", got)
	}
	// The driver does what the preview said once the candidate is applied.
	old := ProcessView(revA, p)
	apply(t, f, renamed(true), revB)
	if it := snap(t, f).Items[id]; it.Station != "review" {
		t.Fatalf("migrated to %s", it.Station)
	}
	if _, r := reconcile(t, f, id, &old); r.Station != "review" || r.To != "update" {
		t.Fatalf("plan %+v", r)
	}
}

// PlanReconcile compares gates, mode and action, and without the old
// policy routes back to the first station after the presenting one.
func TestPlanReconcileComparesStations(t *testing.T) {
	p := reviewProcess(reviewFlow(1))
	old := ProcessView(revA, p)
	it := &Item{ID: "sto_1", Workflow: "delivery", Station: "approval"}
	pres := Presentation{Station: "code", Policy: revA}
	change := func(edit func(*kernel.Process)) Reconcile {
		next := reviewProcess(reviewFlow(2))
		edit(&next)
		return PlanReconcile(it, pres, &old, ProcessView(revB, next))
	}
	station := func(p *kernel.Process, name string, edit func(*kernel.Station)) {
		flow := p.Workflows["delivery"]
		st := flow.Stations[name]
		edit(&st)
		flow.Stations[name] = st
		p.Workflows["delivery"] = flow
	}
	for name, c := range map[string]struct {
		edit func(*kernel.Process)
		to   string
		why  string
	}{
		"gates": {func(p *kernel.Process) {
			station(p, "unit", func(s *kernel.Station) { s.Gates = []string{"unit", "approve"} })
		}, "unit", "gates of unit"},
		"mode":   {func(p *kernel.Process) { station(p, "unit", func(s *kernel.Station) { s.Mode = kernel.Enforce }) }, "unit", "mode of unit"},
		"action": {func(p *kernel.Process) { station(p, "unit", func(s *kernel.Station) { s.Action = "rebase" }) }, "unit", "action of unit"},
		"none":   {func(p *kernel.Process) {}, "", "changed no station"},
		"code":   {func(p *kernel.Process) { station(p, "code", func(s *kernel.Station) { s.Rounds = 9 }) }, "", "changed no station"},
	} {
		if r := change(c.edit); r.To != c.to || !strings.Contains(r.Why, c.why) {
			t.Errorf("%s: plan %+v", name, r)
		}
	}
	if r := PlanReconcile(it, pres, nil, ProcessView(revB, p)); r.To != "unit" || !strings.Contains(r.Why, "cannot be read") {
		t.Fatalf("unreadable old policy: %+v", r)
	}
}

// AC5: validate --plan's preview lists the route-back and re-presentation
// a candidate would lead to, writing nothing.
func TestPreviewReconciles(t *testing.T) {
	f, id, p := atApproval(t)
	s := snap(t, f)
	if got := PreviewReconciles(s, p, revA, nil); len(got) != 0 {
		t.Fatalf("the applied revision previews %+v", got)
	}
	if got := PreviewReconciles(s, p, "", nil); len(got) != 0 {
		t.Fatalf("a working tree that is the applied process previews %+v", got)
	}
	got := PreviewReconciles(s, withUpdate(p), revB, nil)
	if len(got) != 1 || got[0].Item != id || got[0].Station != "approval" || got[0].To != "update" || got[0].Workflow != "delivery" {
		t.Fatalf("preview %+v", got)
	}
	got = PreviewReconciles(s, reviewProcess(reviewFlow(2)), revB, nil)
	if len(got) != 1 || got[0].To != "" {
		t.Fatalf("preview of a re-presentation %+v", got)
	}
	// Already stale under the applied policy: compared with the policy it
	// was presented under, read by load.
	apply(t, f, reviewProcess(reviewFlow(2)), revB)
	s = snap(t, f)
	load := func(rev string) (PolicyView, error) {
		if rev != revA {
			t.Fatalf("loaded %s", rev)
		}
		return ProcessView(revA, p), nil
	}
	got = PreviewReconciles(s, withUpdate(reviewProcess(reviewFlow(2))), revC, load)
	if len(got) != 1 || got[0].To != "update" || got[0].Presented != revA {
		t.Fatalf("preview of a stale presentation %+v", got)
	}
	if it := snap(t, f).Items[id]; it.Station != "approval" {
		t.Fatal("the preview moved the story")
	}
}

// AC6: satelle return: an owner moves an active, unleased item back to an
// earlier station of its route with a reason, round 0, clearing its wait
// and presentation; everyone and everything else is refused.
func TestOwnerReturn(t *testing.T) {
	f, id, _ := atApproval(t)
	for _, c := range []struct{ actor, to, why, want string }{
		{"alice", "code", "redo", "lacks role owner"},
		{"claude", "code", "redo", "is an agent"},
		{"bob", "code", "  ", "says why"},
		{"bob", "approved", "redo", "not a station before approval"},
		{"bob", "approval", "redo", "not a station before approval"},
		{"bob", "nowhere", "redo", "not a station before approval"},
	} {
		if err := f.Return(c.actor, id, c.to, c.why); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s -> %s (%q): %v, want %q", c.actor, c.to, c.why, err, c.want)
		}
	}
	if err := f.Return("bob", "sto_00000000", "code", "redo"); err == nil {
		t.Error("returned an unknown item")
	}
	if err := f.Return("bob", id, "unit", "unit's gate is new"); err != nil {
		t.Fatal(err)
	}
	s := snap(t, f)
	it := s.Items[id]
	if it.Station != "unit" || it.CheckWait != nil || it.Git.Presented != nil || len(it.Rejections) != 0 {
		t.Fatalf("after return: %+v", it)
	}
	returns := eventsOf(s, id, OpReturn)
	if len(returns) != 1 || returns[0].Actor != "bob" || returns[0].ActorKind != "person" {
		t.Fatalf("returns %+v", returns)
	}
	var ev struct {
		From, To, Why string
		Round         *int
	}
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ev); err != nil || ev.From != "approval" || ev.To != "unit" ||
		ev.Why != "unit's gate is new" || ev.Round == nil || *ev.Round != 0 {
		t.Fatalf("return evidence %s", returns[0].Evidence)
	}
}

// AC6: a hold and a live lease refuse a return; the lease is checked
// before the route, so even a return to the item's own station says so.
func TestOwnerReturnRefusesHeldAndLeasedItems(t *testing.T) {
	f, id, _ := atApproval(t)
	if err := f.Park("bob", id, "hold it"); err != nil {
		t.Fatal(err)
	}
	if err := f.Return("bob", id, "code", "rework"); err == nil || !strings.Contains(err.Error(), "held") {
		t.Fatalf("returned a held item: %v", err)
	}
	if err := f.Unpark("bob", id, "go"); err != nil {
		t.Fatal(err)
	}
	if err := f.Return("bob", id, "code", "rework it"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	if err := f.Return("bob", id, "code", "again"); err == nil || !strings.Contains(err.Error(), "leased") {
		t.Fatalf("returned a leased item: %v", err)
	}
	if it := snap(t, f).Items[id]; it.Station != "code" || it.Lease == nil {
		t.Fatalf("after the refused return: %+v", it)
	}
}
