package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	transBase = "2222222222222222222222222222222222222222"
	transTip  = "3333333333333333333333333333333333333333"
	transNext = "4444444444444444444444444444444444444444"
)

type transitions struct {
	t     *testing.T
	f     *Factory
	clock time.Time
	mode  kernel.Mode
}

func transitionProcess(mode kernel.Mode) kernel.Process {
	p := process(kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Mode: mode, Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"scope"}, Failure: "code", Rounds: 3, Next: "unit"},
		"unit":     {Gates: []string{"unit", "vet"}, Failure: "code", Rounds: 2, Next: "approval"},
		"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 2, Next: "done"},
		"done":     {Terminal: true}}})
	p.Gates = map[string]kernel.Gate{
		"scope":   {Kind: "check", Command: "scope", Mode: mode},
		"unit":    {Kind: "check", Command: "unit", Mode: mode},
		"vet":     {Kind: "check", Command: "vet", Mode: mode},
		"approve": {Kind: "approval", Role: "reviewer", Mode: mode},
	}
	p.Members["self"] = kernel.Member{Commands: map[string]string{"scope": "true", "unit": "true", "vet": "true"}}
	p.Agents = map[string]kernel.Agent{
		"claude": {Harness: "claude", Family: "anthropic"},
		"sonnet": {Harness: "claude", Family: "anthropic"},
		"gemini": {Harness: "gemini", Family: "google"},
		"flash":  {Harness: "gemini", Family: "google"},
	}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"paid-service": {Mode: "decision", Role: "operator", Version: 1}}
	return p
}

func newTransitions(t *testing.T, mode kernel.Mode) *transitions {
	t.Helper()
	x := &transitions{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), mode: mode}
	x.f.Clock = func() time.Time { return x.clock }
	for name, p := range map[string]kernel.Principal{
		"claude": {Roles: []string{"developer"}},
		"sonnet": {Roles: []string{"reviewer"}},
		"gemini": {Roles: []string{"reviewer"}},
		"flash":  {Roles: []string{"developer"}},
		"m1":     {Roles: []string{DriverRole}},
	} {
		if err := x.f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.f.ApplyPolicy("bob", "", source(transitionProcess(mode), revA, nil)); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *transitions) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *transitions) story(title string) string {
	x.t.Helper()
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: title})
	if err != nil {
		x.t.Fatal(err)
	}
	return r.ID
}

func (x *transitions) claim(id string) uint64 {
	x.t.Helper()
	it, err := x.f.Claim("m1", Claim{Item: id, For: "claude"})
	if err != nil {
		x.t.Fatal(err)
	}
	return it.Lease.Epoch
}

func (x *transitions) present(id string) Presentation {
	x.t.Helper()
	n := x.claim(id)
	from, rev := "", transTip
	if g := x.state().Items[id].Git; g != nil && g.Pushed != "" {
		from, rev = g.Pushed, transNext
	}
	var p Presentation
	for _, step := range []func() error{
		func() error {
			if from != "" {
				return nil
			}
			return x.f.RecordWorktree("m1", id, n, "story/"+id, transBase)
		},
		func() error { return x.f.Push("claude", id, n, from, rev) },
		func() error { return x.f.PushConfirmed("claude", id, n, rev) },
		func() error { var err error; p, err = x.f.Present("claude", id, n, rev); return err },
	} {
		if err := step(); err != nil {
			x.t.Fatal(err)
		}
	}
	return p
}

func (x *transitions) result(gate, result string, p Presentation) CheckResult {
	r := CheckResult{Gate: gate, Kind: "check", Mode: x.mode, Result: result, Revision: p.Revision, Base: p.Base, Policy: revA,
		GateDigest: BlobDigest([]byte("g")), Output: BlobDigest([]byte("o"))}
	if result == "reject" {
		r.Findings = []Finding{{ID: gate + "-failed", Text: gate + " failed"}}
	}
	return r
}

func (x *transitions) record(id string, results ...CheckResult) error {
	return x.f.RecordChecks(x.state(), id, results)
}

func (x *transitions) atUnit(id string) Presentation {
	x.t.Helper()
	p := x.present(id)
	if err := x.record(id, x.result("scope", "pass", p)); err != nil {
		x.t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "unit" {
		x.t.Fatalf("%s at %s, not unit", id, st)
	}
	return p
}

func (x *transitions) unchanged(id string, before *Item, why string) {
	x.t.Helper()
	if after := x.state().Items[id]; !SameItem(before, after) {
		x.t.Fatalf("%s changed the item: %+v -> %+v", why, before, after)
	}
}

func (x *transitions) standby(id string) (stop func() int64) {
	var claimed atomic.Int64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, err := x.f.Claim("m1", Claim{Item: id, For: "claude"}); err == nil {
				claimed.Add(1)
			}
		}
	}()
	return func() int64 {
		close(done)
		wg.Wait()
		return claimed.Load()
	}
}

func TestTransitionsAC1PresentRecordsThePresentationAndOnlyPassingGatesMoveTheItem(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("presented")
	p := x.present(id)
	s := x.state()
	it := s.Items[id]
	if it.Station != "code" || it.Lease != nil || it.Git.Presented == nil || it.Git.Presented.Revision != transTip {
		t.Fatalf("after present: station %s lease %+v presented %+v", it.Station, it.Lease, it.Git.Presented)
	}
	var ev struct {
		Epoch                  uint64
		Revision, Base, Policy string
	}
	presents := subjectEvents(s, OpPresent, id)
	if len(presents) != 1 || json.Unmarshal([]byte(presents[0].Evidence), &ev) != nil ||
		ev.Revision != transTip || ev.Base != transBase || ev.Policy != revA || ev.Epoch != p.Epoch || ev.Epoch == 0 {
		t.Fatalf("present events %+v", presents)
	}
	if err := x.record(id, x.result("scope", "wait", p)); err != nil {
		t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "code" {
		t.Fatalf("a waiting result moved the item to %s", st)
	}
	if err := x.record(id, x.result("scope", "pass", p)); err != nil {
		t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "unit" {
		t.Fatalf("passing results left the item at %s", st)
	}
}

func TestTransitionsAC2AskEndsTheLeaseAndTheAndonWaitStopsClaimsUntilAnswered(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	if err := x.f.AddPrincipal("bob", "op", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
		t.Fatal(err)
	}
	id := x.story("asks")
	n := x.claim(id)
	stop := x.standby(id)
	ask := decision("Pay for the lookup API?", id)
	ask.Policy, ask.Epoch = "paid-service", n
	r, err := x.f.Ask("claude", ask)
	time.Sleep(20 * time.Millisecond)
	if claims := stop(); claims != 0 {
		t.Fatalf("a standby claimed the item %d times around the ask", claims)
	}
	if err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[id]
	if it.Lease != nil || it.CheckWait == nil || it.CheckWait.Gate != "andon" || it.CheckWait.Cause != r.ID {
		t.Fatalf("after ask: lease %+v wait %+v", it.Lease, it.CheckWait)
	}
	if len(subjectEvents(x.state(), "request.new", r.ID)) != 1 {
		t.Fatal("the request is not recorded")
	}
	for range 2 {
		if _, err := x.f.Claim("m1", Claim{Item: id, For: "claude"}); err == nil || !strings.Contains(err.Error(), "waits on request "+r.ID) {
			t.Fatalf("claimed under an andon wait: %v", err)
		}
		if _, err := x.f.Claim("m1", Claim{Member: "self", For: "claude"}); !errors.Is(err, ErrIdle) {
			t.Fatalf("an open claim took the waiting item: %v", err)
		}
	}
	if err := x.f.Answer("op", r.ID, "pay", ""); err != nil {
		t.Fatal(err)
	}
	if it, err := x.f.Claim("m1", Claim{Item: id, For: "claude"}); err != nil || it.Lease == nil {
		t.Fatalf("the answered item is not claimable: %v", err)
	}
}

func TestTransitionsAC2ClaimClearsOnlyADriverWait(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	driverWait, gateWait := x.story("driver wait"), x.story("gate wait")
	if _, err := x.f.DriverWait(driverWait, "code", "no agent is free"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.RecordVerdict(gateWait, "code", Verdict{Gate: "scope", Result: "wait", Cause: "busy", Evidence: BlobDigest([]byte("e"))}); err != nil {
		t.Fatal(err)
	}
	x.claim(driverWait)
	x.claim(gateWait)
	s := x.state()
	if w := s.Items[driverWait].CheckWait; w != nil {
		t.Fatalf("the claim kept a driver wait: %+v", w)
	}
	if w := s.Items[gateWait].CheckWait; w == nil || w.Gate != "scope" {
		t.Fatalf("the claim cleared a gate's wait: %+v", w)
	}
}

func TestTransitionsAC2FaultInEnforceHoldsTheItemAndEndsTheLeaseAtOnce(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("faults")
	n := x.claim(id)
	before := x.state().Items[id]
	if _, err := x.f.RecordFault("claude", id, FaultReport{Gate: "scope", Cause: "reported", Epoch: n + 1}); !errors.Is(err, ErrFenced) {
		t.Fatalf("a fault under another epoch: %v", err)
	}
	if _, err := x.f.RecordFault("flash", id, FaultReport{Gate: "scope", Cause: "reported", Epoch: n}); !errors.Is(err, ErrFenced) {
		t.Fatalf("a fault by another principal: %v", err)
	}
	x.unchanged(id, before, "a refused fault")
	stop := x.standby(id)
	_, err := x.f.RecordFault("claude", id, FaultReport{Gate: "scope", Cause: "reported", Findings: []string{"F1"}, Epoch: n})
	time.Sleep(20 * time.Millisecond)
	if claims := stop(); claims != 0 {
		t.Fatalf("a standby claimed the item %d times around the fault", claims)
	}
	if err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[id]
	if it.Station != "code" || it.Lease != nil || it.Hold == nil || it.Hold.Station != "code" || ResumeCause(it) != FaultHold {
		t.Fatalf("after an enforced fault: station %s lease %+v hold %+v", it.Station, it.Lease, it.Hold)
	}
	if err := x.f.Resume("bob", id, Resume{Why: "the fault is understood"}); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Hold != nil || it.Station != "code" {
		t.Fatalf("after resume: %+v", it)
	}
}

func TestTransitionsAC2AnEnforcedFaultWithoutALiveLeaseIsAPersonsAct(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	presented, expired := x.story("presented"), x.story("expired")
	p := x.present(presented)
	n := x.claim(expired)
	x.clock = x.clock.Add(48 * time.Hour)
	for _, c := range []struct {
		actor, id string
		epoch     uint64
	}{
		{"claude", presented, p.Epoch},
		{"flash", presented, 0},
		{"claude", expired, n},
		{"flash", expired, 0},
	} {
		before := x.state().Items[c.id]
		if _, err := x.f.RecordFault(c.actor, c.id, FaultReport{Gate: "scope", Cause: "reported", Epoch: c.epoch}); !errors.Is(err, ErrFenced) {
			t.Fatalf("%s faulting %s at epoch %d: %v", c.actor, c.id, c.epoch, err)
		}
		x.unchanged(c.id, before, "a fault with no live lease by an agent")
	}
	if _, err := x.f.RecordFault("bob", presented, FaultReport{Gate: "scope", Cause: "reported"}); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[presented]; it.Hold == nil || ResumeCause(it) != FaultHold {
		t.Fatalf("a person's enforced fault did not hold the item: %+v", it.Hold)
	}
}

func TestTransitionsAC2FaultInObserveKeepsTheLease(t *testing.T) {
	x := newTransitions(t, kernel.Observe)
	id := x.story("observed fault")
	n := x.claim(id)
	if _, err := x.f.RecordFault("claude", id, FaultReport{Gate: "scope", Cause: "reported", Epoch: n}); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[id]
	if it.Hold != nil || it.Lease == nil || it.Lease.Epoch != n {
		t.Fatalf("an observed fault settled the item: hold %+v lease %+v", it.Hold, it.Lease)
	}
	if len(subjectEvents(x.state(), OpFault, id)) != 1 {
		t.Fatal("the fault is not recorded")
	}
}

func TestTransitionsAC3AStationOfTwoGatesMovesOnlyOnBothResultsInOneSubmission(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("two gates")
	p := x.atUnit(id)
	for _, partial := range [][]CheckResult{{x.result("unit", "pass", p)}, {x.result("vet", "pass", p)}} {
		before := x.state().Items[id]
		if err := x.record(id, partial...); err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Fatalf("a single gate's result: %v", err)
		}
		x.unchanged(id, before, "an incomplete submission")
	}
	if err := x.record(id, x.result("unit", "pass", p), x.result("vet", "pass", p)); err != nil {
		t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "approval" {
		t.Fatalf("both gates passed and the item is at %s, not the declared next", st)
	}
}

func TestTransitionsAC4ARejectionReturnsByTheDeclaredReturnAndHoldsWhenRoundsAreSpent(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("rejected")
	p := x.atUnit(id)
	if err := x.record(id, x.result("unit", "reject", p), x.result("vet", "pass", p)); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "code" || it.Hold != nil {
		t.Fatalf("a rejection within rounds: station %s hold %+v", it.Station, it.Hold)
	}
	p = x.present(id)
	if err := x.record(id, x.result("scope", "pass", p)); err != nil {
		t.Fatal(err)
	}
	if err := x.record(id, x.result("unit", "pass", p), x.result("vet", "reject", p)); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "unit" || it.Hold == nil || it.Hold.Station != "unit" {
		t.Fatalf("a rejection with rounds spent: station %s hold %+v", it.Station, it.Hold)
	}
}

func TestTransitionsAC5ResultsForAnotherPresentationStationOrGateAreRefused(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("refused results")
	p := x.atUnit(id)
	stale := p
	stale.Revision = transNext
	undeclared := x.result("lint", "pass", p)
	cases := []struct {
		name string
		pre  Precondition
		set  []CheckResult
	}{
		{"stale presentation", PreconditionOf(x.state(), id), []CheckResult{x.result("unit", "pass", stale), x.result("vet", "pass", stale)}},
		{"undeclared gate", PreconditionOf(x.state(), id), []CheckResult{x.result("unit", "pass", p), undeclared}},
	}
	other := PreconditionOf(x.state(), id)
	other.Station = "code"
	cases = append(cases, struct {
		name string
		pre  Precondition
		set  []CheckResult
	}{"another station", other, []CheckResult{x.result("unit", "pass", p), x.result("vet", "pass", p)}})
	for _, c := range cases {
		before := x.state().Items[id]
		if err := x.f.RecordChecksAt(c.pre, id, c.set); err == nil {
			t.Fatalf("%s: accepted", c.name)
		}
		x.unchanged(id, before, c.name)
	}
}

func TestTransitionsAC7AVerdictNeedsAnotherFamilyAndTheStationsRole(t *testing.T) {
	x := newTransitions(t, kernel.Enforce)
	id := x.story("reviewed")
	p := x.atUnit(id)
	if err := x.record(id, x.result("unit", "pass", p), x.result("vet", "pass", p)); err != nil {
		t.Fatal(err)
	}
	pres, ok := x.state().ReviewPresentation(id)
	if !ok {
		t.Fatal("no presentation to review")
	}
	approve := func(agent, family string) CheckResult {
		sum := BlobDigest([]byte("o"))
		return CheckResult{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass", Revision: pres.Revision, Base: pres.Base,
			Policy: revA, GateDigest: BlobDigest([]byte("g")), Output: sum, Presented: pres.Seq, Round: 1,
			Reviews: []ReviewAttempt{{Agent: agent, Family: family, Session: agent + "-s", Prompt: sum, Context: sum, Output: sum, Result: "pass"}}}
	}
	for _, kind := range []string{"judge", "check"} {
		mislabelled := approve("flash", "google")
		mislabelled.Kind = kind
		before := x.state().Items[id]
		if err := x.f.RecordReviews(x.state(), id, []CheckResult{mislabelled}); err == nil || !strings.Contains(err.Error(), "invalid evidence") {
			t.Fatalf("a review naming the approval gate as %s: %v", kind, err)
		}
		if err := x.record(id, mislabelled); err == nil || !strings.Contains(err.Error(), "invalid evidence") {
			t.Fatalf("a result naming the approval gate as %s: %v", kind, err)
		}
		x.unchanged(id, before, "a result whose kind is not the gate's declared kind")
	}
	for _, c := range []struct{ agent, family, want string }{
		{"sonnet", "anthropic", "an author's family"},
		{"sonnet", "google", "family anthropic in the applied pool"},
		{"flash", "google", "does not hold role reviewer"},
		{"pro", "google", "not an agent of the applied pool"},
	} {
		before := x.state().Items[id]
		if err := x.f.RecordReviews(x.state(), id, []CheckResult{approve(c.agent, c.family)}); !errors.Is(err, ErrIllegalReviewer) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s of %s: %v", c.agent, c.family, err)
		}
		x.unchanged(id, before, "an illegal reviewer's verdict")
	}
	if err := x.f.RecordReviews(x.state(), id, []CheckResult{approve("gemini", "google")}); err != nil {
		t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "done" {
		t.Fatalf("a legal approval left the item at %s", st)
	}
}
