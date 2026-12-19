package factory

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func landProc(edit func(st map[string]kernel.Station, gates map[string]kernel.Gate)) kernel.Process {
	p := reconcileProc(func(st map[string]kernel.Station, gates map[string]kernel.Gate) {
		a := st["approval"]
		a.Next = "land"
		st["approval"] = a
		st["land"] = kernel.Station{Command: "land", Next: "apply"}
		st["apply"] = kernel.Station{Action: "apply", Next: "done"}
		if edit != nil {
			edit(st, gates)
		}
	})
	if edit != nil {
		flow := p.Workflows["delivery"]
		flow.Version++
		p.Workflows["delivery"] = flow
	}
	return p
}

func addLandCommand(p kernel.Process) kernel.Process {
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"test": "true", "vet": "true", "land": "true"}}}
	return p
}

type landFixture struct {
	*reconcileFixture
	applier string
}

const tipA = "9999999999999999999999999999999999999999"

func newLandFixture(t *testing.T) *landFixture {
	t.Helper()
	x := &landFixture{reconcileFixture: newReconcileFixtureOn(t, addLandCommand(landProc(nil)), "unit")}
	if err := x.f.AddPrincipal("bob", "gemini", kernel.Principal{Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "apply me"})
	if err != nil {
		t.Fatal(err)
	}
	x.applier = r.ID
	x.toApproval(x.applier, tipA)
	x.approve(x.id, tipR)
	x.approve(x.applier, tipA)
	return x
}

func (x *landFixture) toApproval(id, tip string) {
	x.t.Helper()
	it, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		x.t.Fatal(err)
	}
	e := it.Lease.Epoch
	for _, step := range []error{
		x.f.RecordWorktree("claude", id, e, "story/"+id, baseR),
		x.f.Push("claude", id, e, "", tip),
		x.f.PushConfirmed("claude", id, e, tip),
	} {
		if step != nil {
			x.t.Fatal(step)
		}
	}
	if _, err := x.f.Present("claude", id, e, tip); err != nil {
		x.t.Fatal(err)
	}
	if err := x.f.AdvanceUngated(x.state(), id); err != nil {
		x.t.Fatal(err)
	}
	s := x.state()
	results := []CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: tip, Base: baseR,
		Policy: s.Policy.Revision, GateDigest: digestR, Command: "test", Output: digestR}}
	if err := x.f.RecordChecks(s, id, results); err != nil {
		x.t.Fatal(err)
	}
	if st := x.state().Items[id].Station; st != "approval" {
		x.t.Fatalf("%s at %s, not approval", id, st)
	}
}

func (x *landFixture) approve(id, tip string) {
	x.t.Helper()
	s := x.state()
	p, ok := s.ReviewPresentation(id)
	if !ok {
		x.t.Fatalf("approval of %s has nothing to review", id)
	}
	results := []CheckResult{{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass", Revision: tip, Base: baseR,
		Policy: s.Policy.Revision, GateDigest: digestR, Output: digestR, Presented: p.Seq,
		Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s-" + id, Prompt: digestR, Context: digestR, Output: digestR, Result: "pass"}}}}
	if err := x.f.RecordReviews(s, id, results); err != nil {
		x.t.Fatal(err)
	}
	s = x.state()
	if it := s.Items[id]; it.Station != "land" {
		x.t.Fatalf("%s at %s, not land", id, it.Station)
	}
	if got, ok := s.ReviewPresentation(id); !ok || got.Policy != s.Policy.Revision {
		x.t.Fatalf("land of %s has no reviewed revision: %+v %v", id, got, ok)
	}
}

func (x *landFixture) applyVia(proc kernel.Process, rev string) {
	x.t.Helper()
	if err := x.f.RecordLanding("bob", x.applier, 0, rev); err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.f.ApplyFromStation("bob", x.applier, 0, "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil }); err != nil {
		x.t.Fatal(err)
	}
	if s := x.state(); s.Policy.Revision != rev || !s.Items[x.applier].Done {
		x.t.Fatalf("applied %s, applier %+v", s.Policy.Revision, s.Items[x.applier])
	}
}

func TestAC1ALandStationStoryIsRepresentedUnderTheAppliedPolicyAndLands(t *testing.T) {
	x := newLandFixture(t)
	x.applyVia(addLandCommand(landProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
		a := st["approval"]
		a.Rounds = 4
		st["approval"] = a
	})), polV2)
	if _, ok := x.state().ReviewPresentation(x.id); ok {
		t.Fatal("land reviews a presentation made under v1")
	}
	r, ok := x.plan()
	if !ok || r.To != "" || r.Station != "land" || r.Previous != polV1 || r.Policy != polV2 || r.Revision != tipR {
		t.Fatalf("plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	got, ok := s.ReviewPresentation(x.id)
	if !ok || got.Policy != polV2 || got.Revision != tipR || got.By != "satelle" {
		t.Fatalf("review presentation %+v %v", got, ok)
	}
	if it := s.Items[x.id]; it.Station != "land" || len(it.Rejections) != 0 {
		t.Fatalf("after the re-presentation: %+v", it)
	}
	if _, ok := x.plan(); ok {
		t.Fatal("a current presentation is reconciled again")
	}
	if err := x.f.RecordLanding("bob", x.id, 0, tipR); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[x.id]; it.Station != "apply" {
		t.Fatalf("landed at %s, not apply", it.Station)
	}
}

func TestAC2ALandStationStoryReturnsToTheEarliestChangedStation(t *testing.T) {
	x := newLandFixture(t)
	x.applyVia(addLandCommand(landProc(func(_ map[string]kernel.Station, gates map[string]kernel.Gate) {
		g := gates["unit"]
		g.Timeout = "6m"
		gates["unit"] = g
	})), polV2)
	r, ok := x.plan()
	if !ok || r.To != "unit" || r.Station != "land" || !strings.Contains(r.Reason, "gate unit") {
		t.Fatalf("plan %+v %v", r, ok)
	}
	if err := x.f.RecordReconcile(x.state(), r); err != nil {
		t.Fatal(err)
	}
	it := x.state().Items[x.id]
	if it.Station != "unit" || it.Git.Presented != nil || len(it.Rejections) != 0 {
		t.Fatalf("after the route-back: %+v", it)
	}
	returns := x.events(OpReturn)
	if len(returns) != 1 || returns[0].Actor != "satelle" {
		t.Fatalf("returns: %+v", returns)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ev); err != nil || ev["cause"] != CausePolicy || ev["round"] != float64(0) ||
		ev["from"] != "land" || ev["to"] != "unit" || ev["policy"] != polV2 || ev["previous"] != polV1 {
		t.Fatalf("return evidence: %v %v", ev, err)
	}
}

func TestCommandAfterJudgeIsOnlyACommandStationPastAJudge(t *testing.T) {
	p := addLandCommand(landProc(func(st map[string]kernel.Station, _ map[string]kernel.Gate) {
		st["early"] = kernel.Station{Command: "land", Next: "code"}
	}))
	flow := p.Workflows["delivery"]
	flow.Start = "early"
	for station, want := range map[string]bool{"land": true, "early": false, "approval": false, "unit": false, "apply": false} {
		if got := CommandAfterJudge(p.Gates, flow, station); got != want {
			t.Fatalf("CommandAfterJudge(%s) = %v, want %v", station, got, want)
		}
	}
}
