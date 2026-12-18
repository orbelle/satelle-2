package factory

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

type pendingFixture struct {
	t     *testing.T
	f     *Factory
	clock time.Time
	proc  kernel.Process
	sum   string
}

func pendingCode() kernel.Flow {
	return kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "done"},
			"done": {Terminal: true},
		}}
}

func pendingShip() kernel.Flow {
	return kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "land",
		Stations: map[string]kernel.Station{
			"land":  {Command: "land", Next: "apply"},
			"apply": {Action: "apply", Next: "done"},
			"done":  {Terminal: true},
		}}
}

func newPendingFixture(t *testing.T, flows ...kernel.Flow) *pendingFixture {
	t.Helper()
	x := &pendingFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	x.proc = process(append([]kernel.Flow{pendingCode()}, flows...)...)
	x.proc.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true"}}
	x.proc.Gates = map[string]kernel.Gate{"inside": {Kind: "check", Builtin: "scope"}, "look": {Kind: "judge"}}
	if _, err := x.f.ApplyPolicy("bob", "", source(x.proc, polA, nil)); err != nil {
		t.Fatal(err)
	}
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	sum, err := x.f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	x.sum = sum
	return x
}

func (x *pendingFixture) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *pendingFixture) present(title string) string {
	x.t.Helper()
	return x.presentOn(title, "delivery")
}

func (x *pendingFixture) presentOn(title, workflow string) string {
	t := x.t
	t.Helper()
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: title, Workflow: workflow})
	if err != nil {
		t.Fatal(err)
	}
	id := r.ID
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	return id
}

func (x *pendingFixture) pass(id, policy string) {
	x.t.Helper()
	if err := x.f.RecordChecks(x.state(), id, []CheckResult{{Kind: "check", Gate: "inside", Result: "pass", Policy: policy,
		Revision: tipB, Base: polA, Output: x.sum, GateDigest: BlobDigest([]byte("inside"))}}); err != nil {
		x.t.Fatal(err)
	}
}

func (x *pendingFixture) apply(rev string, whenClear bool) (ApplyReport, error) {
	return x.f.ApplyPolicyWhen("bob", ApplyRequest{WhenClear: whenClear}, source(x.proc, rev, nil))
}

func sortedIDs(ids ...string) []string {
	return slices.Sorted(slices.Values(ids))
}

func eventsOf(s *State, op string) []Event {
	var out []Event
	for _, e := range s.Events {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

func TestAC1WhenClearRecordsAPendingApplyNamingTheWaitingStoriesAndAppliesNothing(t *testing.T) {
	x := newPendingFixture(t)
	one, two := x.present("one"), x.present("two")
	rep, err := x.apply(tipC, true)
	if err != nil || rep.Pending == nil || rep.Pending.Revision != tipC || !slices.Equal(rep.Pending.Waits, sortedIDs(one, two)) || rep.Pending.By != "bob" {
		t.Fatalf("when-clear: %+v %v", rep.Pending, err)
	}
	s := x.state()
	if s.Policy.Revision != polA || s.Pending == nil || s.Pending.Seq == 0 || !slices.Equal(s.ApplyBlockers(), sortedIDs(one, two)) {
		t.Fatalf("after when-clear: policy %s pending %+v", s.Policy.Revision, s.Pending)
	}
	recorded := eventsOf(s, OpApplyPending)
	if len(recorded) != 1 || recorded[0].Subject != tipC || recorded[0].Actor != "bob" || !strings.Contains(recorded[0].Evidence, one) || !strings.Contains(recorded[0].Evidence, two) {
		t.Fatalf("pending events: %+v", recorded)
	}
	if len(eventsOf(s, "policy.apply")) != 1 {
		t.Fatal("when-clear applied the policy")
	}
	before := ledgerBytes(t, x.f)
	if again, err := x.apply(tipC, true); err != nil || again.Pending == nil || again.Pending.Seq != s.Pending.Seq || ledgerBytes(t, x.f) != before {
		t.Fatalf("a repeated when-clear: %+v %v", again.Pending, err)
	}
	for _, c := range []struct {
		rev       string
		whenClear bool
	}{{tipC, false}, {revD, true}} {
		if _, err := x.apply(c.rev, c.whenClear); !errors.Is(err, ErrApplyPending) || !strings.Contains(err.Error(), "--cancel") {
			t.Fatalf("apply %s (when-clear %v) beside a pending apply: %v", c.rev, c.whenClear, err)
		}
	}
	if ledgerBytes(t, x.f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
}

func TestAC1AnApplyStationThatMeetsWaitingStoriesRecordsAPendingApply(t *testing.T) {
	x := newPendingFixture(t, pendingShip())
	waiting := x.present("waiting")
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "process change", Workflow: "substrate"})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLanding("bob", r.ID, 0, tipC); err != nil {
		t.Fatal(err)
	}
	rep, err := x.f.ApplyFromStation("bob", r.ID, 0, "", source(x.proc, tipC, nil))
	if err != nil || rep.Pending == nil || rep.Pending.Via != r.ID || !slices.Equal(rep.Pending.Waits, []string{waiting}) {
		t.Fatalf("apply station: %+v %v", rep, err)
	}
	if s := x.state(); s.Policy.Revision != polA || s.Items[r.ID].Station != "apply" {
		t.Fatalf("the apply station applied: policy %s, %s at %s", s.Policy.Revision, r.ID, s.Items[r.ID].Station)
	}
	x.pass(waiting, polA)
	x.clock = x.clock.Add(90 * time.Second)
	rep, err = x.f.ApplyPending(source(x.proc, tipC, nil))
	if err != nil || rep.Via != r.ID || rep.WaitedMS != 90000 {
		t.Fatalf("pending apply via the station: %+v %v", rep, err)
	}
	s := x.state()
	if it := s.Items[r.ID]; s.Policy.Revision != tipC || s.Pending != nil || !it.Done || it.Station != "done" {
		t.Fatalf("after the pending apply: policy %s pending %+v item %+v", s.Policy.Revision, s.Pending, it)
	}
}

func TestAC2ThePendingApplyWaitsOnlyForPresentationsMadeBeforeItAndRecordsTheWait(t *testing.T) {
	x := newPendingFixture(t)
	one, two := x.present("one"), x.present("two")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	later := x.present("later")
	s := x.state()
	if !slices.Equal(s.ApplyBlockers(), sortedIDs(one, two)) || s.GateRunAllowed(later) || !s.GateRunAllowed(one) {
		t.Fatalf("blockers %v; later may run gates: %v", s.ApplyBlockers(), s.GateRunAllowed(later))
	}
	x.pass(one, polA)
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err == nil || !strings.Contains(err.Error(), two) || strings.Contains(err.Error(), later) {
		t.Fatalf("applied with %s still waiting: %v", two, err)
	}
	x.pass(two, polA)
	x.clock = x.clock.Add(7 * time.Minute)
	rep, err := x.f.ApplyPending(source(x.proc, tipC, nil))
	if err != nil || rep.Revision != tipC || rep.WaitedMS != (7*time.Minute).Milliseconds() {
		t.Fatalf("pending apply: %+v %v", rep, err)
	}
	s = x.state()
	applied := eventsOf(s, "policy.apply")
	var ev struct {
		Pending     uint64 `json:"pending"`
		WaitedMS    int64  `json:"waited_ms"`
		RequestedBy string `json:"requested_by"`
	}
	last := applied[len(applied)-1]
	if s.Policy.Revision != tipC || s.Pending != nil || last.Actor != "satelle" || json.Unmarshal([]byte(last.Evidence), &ev) != nil ||
		ev.Pending == 0 || ev.WaitedMS != 420000 || ev.RequestedBy != "bob" {
		t.Fatalf("applied: policy %s pending %+v event %+v", s.Policy.Revision, s.Pending, last)
	}
	if p, ok := s.PresentedRevision(later); !ok || p.Policy != polA || !s.GateRunAllowed(later) {
		t.Fatalf("the later presentation: %+v %v", p, ok)
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); !errors.Is(err, ErrNoPendingApply) {
		t.Fatalf("a second pending apply: %v", err)
	}
}

func TestAC4AnOverduePendingApplyRaisesOneAndonAndAnOwnerCancelsIt(t *testing.T) {
	x := newPendingFixture(t)
	stuck := x.present("stuck")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	seq := x.state().Pending.Seq
	limit := kernel.Driver{}.ApplyLimit()
	if limit != 10*time.Minute {
		t.Fatalf("AC4: default limit %s", limit)
	}
	x.clock = x.clock.Add(9 * time.Minute)
	if wrote, err := x.f.RecordApplyOverdue(seq, limit, ""); wrote || err != nil {
		t.Fatalf("an andon before the limit: %v %v", wrote, err)
	}
	x.clock = x.clock.Add(2 * time.Minute)
	for i := range 2 {
		wrote, err := x.f.RecordApplyOverdue(seq, limit, "")
		if err != nil || wrote != (i == 0) {
			t.Fatalf("andon %d: %v %v", i, wrote, err)
		}
	}
	s := x.state()
	andons := eventsOf(s, OpApplyOverdue)
	if len(andons) != 1 || !strings.HasPrefix(andons[0].Operation, "andon.") || !strings.Contains(andons[0].Evidence, stuck) || !s.Pending.Overdue || s.Pending.Revision != tipC {
		t.Fatalf("andons %+v pending %+v", andons, s.Pending)
	}
	if _, err := x.f.CancelPendingApply("claude", "not mine"); err == nil || x.state().Pending == nil {
		t.Fatalf("an agent cancelled the pending apply: %v", err)
	}
	p, err := x.f.CancelPendingApply("bob", "too long")
	if err != nil || p.Revision != tipC {
		t.Fatalf("cancel: %+v %v", p, err)
	}
	s = x.state()
	cancelled := eventsOf(s, OpApplyCancel)
	if s.Pending != nil || s.Policy.Revision != polA || len(cancelled) != 1 || cancelled[0].Actor != "bob" || !strings.Contains(cancelled[0].Evidence, "too long") || !s.GateRunAllowed(stuck) {
		t.Fatalf("after cancel: pending %+v events %+v", s.Pending, cancelled)
	}
	if _, err := x.f.CancelPendingApply("bob", ""); !errors.Is(err, ErrNoPendingApply) {
		t.Fatalf("cancel with nothing pending: %v", err)
	}
}

func TestAC4ApplyWaitIsDeclaredUnderDriver(t *testing.T) {
	if got := (kernel.Driver{ApplyWait: "45m"}).ApplyLimit(); got != 45*time.Minute {
		t.Fatalf("apply_wait 45m: %s", got)
	}
}

func TestAC5AParkedPresentationDoesNotBlockTheApplyAndIsRepresentedWhenUnparked(t *testing.T) {
	x := newPendingFixture(t)
	parked := x.present("parked")
	if err := x.f.Park("bob", parked, "later"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.apply(tipC, false); err != nil {
		t.Fatalf("a parked presentation blocked the apply: %v", err)
	}
	if err := x.f.Unpark("bob", parked, "now"); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	prior := func(string) (PolicyDefs, error) { return PolicyDefs{}, errors.New("not read") }
	r, ok, err := PlanReconcile(s, parked, s.Policy.Defs(), prior)
	if err != nil || !ok || r.To != "" || r.Previous != polA || r.Policy != tipC {
		t.Fatalf("plan: %+v %v %v", r, ok, err)
	}
	if err := x.f.RecordReconcile(s, r); err != nil {
		t.Fatal(err)
	}
	s = x.state()
	if p, ok := s.PresentedRevision(parked); !ok || p.Policy != tipC || p.Station != "code" || p.Revision != tipB {
		t.Fatalf("re-presented: %+v %v", p, ok)
	}
	x.pass(parked, tipC)
	if it := x.state().Items[parked]; it.Station != "done" {
		t.Fatalf("%s at %s", parked, it.Station)
	}
}

func TestAC5AParkedPresentationAtAGatedRebaseStationIsRepresentedForItsGates(t *testing.T) {
	rebased := kernel.Flow{Name: "rebased", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":   {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"inside"}, Failure: "code", Rounds: 3, Next: "update"},
			"update": {Action: "rebase", Gates: []string{"inside"}, Next: "done"},
			"done":   {Terminal: true},
		}}
	x := newPendingFixture(t, rebased)
	id := x.presentOn("rebased", "rebased")
	x.pass(id, polA)
	before := x.state()
	if it := before.Items[id]; it.Station != "update" {
		t.Fatalf("%s at %s", id, it.Station)
	}
	if err := x.f.RecordRebase(before, id, Rebase{Station: "update", From: tipB, Main: polA, Revision: tipB, Base: polA}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Park("bob", id, "later"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.apply(tipC, false); err != nil {
		t.Fatalf("a parked presentation blocked the apply: %v", err)
	}
	if err := x.f.Unpark("bob", id, "now"); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	prior := func(string) (PolicyDefs, error) { return PolicyDefs{}, errors.New("not read") }
	r, ok, err := PlanReconcile(s, id, s.Policy.Defs(), prior)
	if err != nil || !ok || r.To != "" || r.Station != "update" || r.Policy != tipC {
		t.Fatalf("plan: %+v %v %v", r, ok, err)
	}
	if err := x.f.RecordReconcile(s, r); err != nil {
		t.Fatal(err)
	}
	s = x.state()
	if p, ok := s.PresentedRevision(id); !ok || p.Policy != tipC || p.Station != "update" {
		t.Fatalf("re-presented: %+v %v", p, ok)
	}
	if g := s.Items[id].Git.Presented; g == nil || g.Policy != tipC || g.Station != "update" {
		t.Fatalf("the presentation its gates check: %+v", g)
	}
	if _, ok, err := PlanReconcile(s, id, s.Policy.Defs(), prior); ok || err != nil {
		t.Fatalf("reconciled twice: %v %v", ok, err)
	}
	x.pass(id, tipC)
	if it := x.state().Items[id]; it.Station != "done" {
		t.Fatalf("%s at %s after its gates under %s", id, it.Station, tipC)
	}
}

func TestAC2APendingApplyStillInTheWayOrUnreadableIsNotRefused(t *testing.T) {
	x := newPendingFixture(t)
	id := x.present("waiting")
	if _, err := x.apply(tipC, true); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipC, nil)); err == nil || errors.Is(err, ErrPendingRefused) || !strings.Contains(err.Error(), id) {
		t.Fatalf("a pending apply still in the way: %v", err)
	}
	x.pass(id, polA)
	unreadable := func(kernel.Authority, string) (kernel.Process, string, error) {
		return kernel.Process{}, "", errors.New("fetch failed")
	}
	if _, err := x.f.ApplyPending(unreadable); err == nil || errors.Is(err, ErrPendingRefused) {
		t.Fatalf("an unreadable source: %v", err)
	}
	if _, err := x.f.ApplyPending(source(x.proc, tipB, nil)); !errors.Is(err, ErrPendingRefused) {
		t.Fatalf("a source resolving another revision: %v", err)
	}
	if s := x.state(); s.Pending == nil || s.Policy.Revision != polA {
		t.Fatalf("pending %+v policy %s", s.Pending, s.Policy.Revision)
	}
}

func TestAC6APlainApplyOverWaitingStoriesIsRefusedNamingWhenClear(t *testing.T) {
	x := newPendingFixture(t)
	id := x.present("waiting")
	before := x.state()
	if _, err := x.apply(tipC, false); err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "--when-clear") {
		t.Fatalf("plain apply: %v", err)
	}
	if after := x.state(); after.Pending != nil || len(after.Events) != len(before.Events) || !reflect.DeepEqual(after.Items[id], before.Items[id]) {
		t.Fatal("a refused apply changed the ledger")
	}
}

func TestAC2NoCandidateOpensWhileAnApplyIsPending(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	if err := f.update(func(s *State) error {
		s.Pending = &PendingApply{Revision: revB, Branch: DefaultBranch, By: "bob", Seq: s.Sequence}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}}); !errors.Is(err, ErrApplyPending) {
		t.Fatalf("a candidate opened while an apply was pending: %v", err)
	}
	if _, err := f.CancelPendingApply("bob", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}}); err != nil {
		t.Fatalf("no candidate after the cancel: %v", err)
	}
}
