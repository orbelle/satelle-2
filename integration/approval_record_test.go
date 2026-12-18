package integration

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	apRevA   = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	apRevB   = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	apRevC   = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	apBase   = "d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4"
	apWork   = "e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5"
	apDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	apOther  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
)

type approvalLedger struct {
	t       *testing.T
	f       *factory.Factory
	applied map[string]kernel.Process
}

func approvalProcess(levels bool, version int, unitGates []string, migrate map[string]string) kernel.Process {
	return approvalProcessAt(levels, version, "unit", "code", unitGates, migrate)
}

func approvalProcessAt(levels bool, version int, unit, unitReturn string, unitGates []string, migrate map[string]string) kernel.Process {
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: version, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: unit},
		unit:       {Gates: unitGates, Failure: unitReturn, Rounds: 3, Next: "approval"},
		"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 3, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	if levels {
		flow.Risk.Levels = map[string]kernel.RiskLevel{
			"normal": {AtRaise: kernel.AtRaiseProceed, AtApproval: kernel.AtApprovalProceed},
			"high":   {AtRaise: kernel.AtRaiseReturn, AtApproval: kernel.AtApprovalAndon, Request: "risky"},
		}
	}
	if migrate != nil {
		flow.Migrate.From = map[string]struct{ Stations map[string]string }{"1": {Stations: migrate}}
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
	p.Gates = map[string]kernel.Gate{
		"unit":    {Kind: "check", Command: "test", Mode: kernel.Enforce},
		"lint":    {Kind: "check", Command: "test", Mode: kernel.Enforce},
		"approve": {Kind: "approval", Role: "reviewer", Mode: kernel.Enforce},
	}
	p.Members = map[string]kernel.Member{"self": {DefaultWorkflow: "delivery", Commands: map[string]string{"test": "true"}}}
	p.Shapes = map[string]kernel.Shape{"story": {Criteria: "Acceptance criteria"}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"risky": {Mode: "approval", Role: "operator", Version: 1}}
	return p
}

func newApprovalLedger(t *testing.T, proc kernel.Process) *approvalLedger {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "approval", factory.Owner{Name: "bob", OSUser: "bob", Origin: factory.Origin{Host: "nuc", Session: "s-init"}})
	if err != nil {
		t.Fatal(err)
	}
	x := &approvalLedger{t: t, f: f, applied: map[string]kernel.Process{}}
	x.must(f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}))
	x.must(f.AddPrincipal("bob", "gem", kernel.Principal{Roles: []string{"reviewer"}}))
	x.must(f.AddPrincipal("bob", "op", kernel.Principal{Roles: []string{"operator"}, Person: true}))
	x.apply(proc, apRevA)
	return x
}

func (x *approvalLedger) must(err error) {
	x.t.Helper()
	if err != nil {
		x.t.Fatal(err)
	}
}

func (x *approvalLedger) snap() *factory.State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	x.must(err)
	return s
}

func (x *approvalLedger) apply(proc kernel.Process, rev string) {
	x.t.Helper()
	_, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil })
	x.must(err)
	x.applied[rev] = proc
}

func (x *approvalLedger) story(title string) string {
	x.t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Category: "feature", Body: "## Intent\nshow the holder\n\n## Acceptance criteria\n" +
		"1. Given a leased story, when I run status, then the holder is shown.\n2. Given a free story, when I run status, then no holder is shown.\n"})
	x.must(err)
	_, err = x.f.ConfirmStory("bob", r.ID)
	x.must(err)
	it, err := x.f.Claim("dev", factory.Claim{Item: r.ID})
	x.must(err)
	n := it.Lease.Epoch
	x.must(x.f.RecordWorktree("dev", r.ID, n, "story/"+r.ID, apBase))
	x.must(x.f.Push("dev", r.ID, n, "", apWork))
	x.must(x.f.PushConfirmed("dev", r.ID, n, apWork))
	_, err = x.f.Present("dev", r.ID, n, apWork)
	x.must(err)
	x.must(x.f.AdvanceUngated(x.snap(), r.ID))
	return r.ID
}

func (x *approvalLedger) unit(id, result string, gates ...string) {
	x.t.Helper()
	s := x.snap()
	var results []factory.CheckResult
	for _, g := range gates {
		results = append(results, factory.CheckResult{Gate: g, Kind: "check", Mode: kernel.Enforce, Result: result,
			Revision: apWork, Base: apBase, Policy: s.Policy.Revision, GateDigest: apDigest, Command: "true", Output: apDigest})
	}
	x.must(x.f.RecordChecks(s, id, results))
}

func (x *approvalLedger) reconcile(id string) {
	x.t.Helper()
	s := x.snap()
	p, ok := s.LastPresentation(id)
	if !ok {
		x.t.Fatalf("%s has no presentation", id)
	}
	it := s.Items[id]
	prior := factory.DefsOf(p.Policy, x.applied[p.Policy])
	x.must(x.f.RecordReconcile(s, factory.Reconcile{Item: id, Workflow: it.Workflow, Station: it.Station, Policy: s.Policy.Revision,
		Previous: p.Policy, Presented: p.Seq, Revision: it.Git.Pushed, Base: it.Git.Base, Prior: &prior}))
}

func (x *approvalLedger) approve(id string, risk *factory.RiskVerdict, digests map[string]string) {
	x.t.Helper()
	x.approveAfter(id, risk, digests, nil)
}

func (x *approvalLedger) approveAfter(id string, risk *factory.RiskVerdict, digests map[string]string, leading []string) {
	x.t.Helper()
	s := x.snap()
	p, ok := s.ReviewPresentation(id)
	if !ok {
		x.t.Fatalf("%s has no presentation to review: %+v", id, s.Items[id])
	}
	vote := factory.ReviewAttempt{Agent: "gem", Family: "google", Session: id + "-gem", Prompt: apDigest, Context: apDigest, Output: apDigest,
		Result: "pass", Risk: risk, Evidence: []factory.CriterionEvidence{{ID: "AC1", Evidence: "gate:unit the holder is shown"},
			{ID: "AC2", Evidence: "cmd/satelle/status.go:4 no holder for a free story"}}}
	var results []factory.CheckResult
	for _, g := range leading {
		results = append(results, factory.CheckResult{Gate: g, Kind: "check", Mode: kernel.Enforce, Result: "pass",
			Revision: p.Revision, Base: p.Base, Policy: p.Policy, GateDigest: apDigest, Command: "true", Output: apDigest, Presented: p.Seq})
	}
	results = append(results, factory.CheckResult{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "pass",
		Revision: p.Revision, Base: p.Base, Policy: p.Policy, GateDigest: apDigest, Output: apDigest, Presented: p.Seq, Round: 1,
		Reviews: []factory.ReviewAttempt{vote}, Digests: digests})
	x.must(x.f.RecordReviews(s, id, results))
}

func normalRisk() *factory.RiskVerdict {
	return &factory.RiskVerdict{Level: "normal", Reason: "tested in depth", Rank: 0, Highest: "high"}
}

func (x *approvalLedger) failedAndAsked(id, cause, station, gate string) (*factory.State, factory.ApprovalRecord) {
	x.t.Helper()
	s := x.snap()
	rec, ok := s.LastApproval(id)
	if !ok {
		x.t.Fatalf("no approval recorded for %s", id)
	}
	found := false
	for _, f := range rec.ProcessFailures {
		if f.Cause == cause && f.Station == station && f.Gate == gate {
			found = true
		}
	}
	if !found || rec.Level != "high" || rec.Action != factory.ActionAndon || rec.Approver != "gem" || rec.Family != "google" {
		x.t.Fatalf("approval record lacks the %s process failure at %s %s with the highest level and its andon action: %+v", cause, station, gate, rec)
	}
	it := s.Items[id]
	if it.Station != "approval" || it.CheckWait == nil || it.CheckWait.Gate != "andon" {
		x.t.Fatalf("the item did not wait on an Andon request: %+v", it)
	}
	req := s.Items[it.CheckWait.Cause]
	if req == nil || req.Andon == nil || req.Andon.Item != id || req.Andon.Revision != apWork || req.Andon.Risk != "high" ||
		!strings.Contains(req.Andon.Why, cause) {
		x.t.Fatalf("Andon request: %+v", req)
	}
	as := s.Assessments(id)
	if len(as) == 0 || as[len(as)-1].Level != "high" || as[len(as)-1].Failure != factory.ResumeProcess {
		x.t.Fatalf("risk.assessed at approval does not carry the highest level as a process failure: %+v", as)
	}
	return s, rec
}

func TestApprovalAC3AMissingGateResultIsRoutedBackByTheKernel(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	id := x.story("missing lint result")
	x.unit(id, "pass", "unit")
	x.apply(approvalProcess(true, 2, []string{"unit", "lint"}, nil), apRevB)
	x.reconcile(id)
	if it := x.snap().Items[id]; it.Station != "unit" || it.Git.Presented != nil {
		t.Fatalf("the kernel did not route the item back to the station whose gates changed: %+v", it)
	}
	x.unit(id, "pass", "unit", "lint")
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("both gates passed and the item is at %s", it.Station)
	}
}

func TestApprovalAC3AStaleGateResultIsAProcessFailure(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	id := x.story("stale unit digest")
	x.unit(id, "pass", "unit")
	x.approve(id, normalRisk(), map[string]string{"unit/unit": apOther})
	_, rec := x.failedAndAsked(id, factory.FailureStale, "unit", "unit")
	if !strings.Contains(factory.ApprovalLines([]factory.ApprovalRecord{rec})[0], "level high") {
		t.Fatalf("lines: %v", factory.ApprovalLines([]factory.ApprovalRecord{rec}))
	}
}

func TestApprovalAC3AFailedGateResultIsAProcessFailure(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcessAt(true, 1, "unit", "approval", []string{"unit"}, nil))
	id := x.story("failed unit returned forward")
	x.unit(id, "reject", "unit")
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("the workflow's return route did not take the item to approval: %+v", it)
	}
	x.approve(id, normalRisk(), nil)
	x.failedAndAsked(id, factory.FailureFailed, "unit", "unit")
}

func TestApprovalAC4AStationSkippedByAMigrationIsRoutedBackByTheKernel(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	id := x.story("unit skipped by a migration")
	x.apply(approvalProcessAt(true, 2, "check", "code", []string{"unit"}, map[string]string{"unit": "approval"}), apRevB)
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("not migrated to approval: %+v", it)
	}
	x.reconcile(id)
	s := x.snap()
	if it := s.Items[id]; it.Station != "check" || it.Git.Presented != nil {
		t.Fatalf("the kernel did not route the item back to the station the migration skipped: %+v", it)
	}
	var back struct{ To, Cause string }
	returns := events(s, id, factory.OpReturn)
	if len(returns) != 1 || json.Unmarshal([]byte(returns[0].Evidence), &back) != nil || back.To != "check" || back.Cause != factory.CausePolicy {
		t.Fatalf("returns %+v", returns)
	}
}

func TestApprovalAC6AGarbledRatingIsAProcessFailure(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	id := x.story("no RISK line")
	x.unit(id, "pass", "unit")
	x.approve(id, &factory.RiskVerdict{Level: "high", Rank: 1, Highest: "high", Defect: "no RISK line"}, nil)
	x.failedAndAsked(id, factory.FailureGarbled, "", "approve")
}

func TestApprovalAC2AProcessFailureWithNoLevelsRefusesTheApproval(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(false, 1, []string{"unit"}, nil))
	id := x.story("refused approval")
	x.unit(id, "pass", "unit")
	x.approve(id, nil, map[string]string{"unit/unit": apOther})
	s := x.snap()
	it := s.Items[id]
	rec, ok := s.LastApproval(id)
	if !ok || !strings.Contains(rec.Refused, "stale at unit gate unit") || it.Hold == nil || it.Station != "approval" || factory.ResumeCause(it) != factory.ResumeProcess {
		t.Fatalf("the approval was not refused naming the cause: %+v %+v", rec, it)
	}
	for _, other := range s.Items {
		if other.Kind == factory.RequestKind {
			t.Fatalf("a refusal opened a request: %+v", other.Andon)
		}
	}
}

func TestApprovalAC2AFollowedWorkflowAdvancesOnTheAgentsApproval(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	id := x.story("followed")
	x.unit(id, "pass", "unit")
	x.approve(id, normalRisk(), map[string]string{"unit/unit": apDigest})
	s := x.snap()
	rec, _ := s.LastApproval(id)
	if it := s.Items[id]; it.Station != "approved" || len(rec.ProcessFailures) > 0 || rec.Level != "normal" || rec.Action != factory.ActionProceed {
		t.Fatalf("a followed workflow did not advance on the agent's approval: %+v %+v", it, rec)
	}
	if len(rec.WorkflowFollowed) != 2 || rec.WorkflowFollowed[0].Station != "unit" || rec.WorkflowFollowed[0].Revision != apWork ||
		rec.WorkflowFollowed[0].GateDigest != apDigest || rec.WorkflowFollowed[1].Gate != "approve" || len(rec.Criteria) != 2 {
		t.Fatalf("approval record: %+v", rec)
	}
}

func TestApprovalAC8AnAnswerIsScopedToTheItemAndRevision(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, approvalProcess(true, 1, []string{"unit"}, nil))
	answered := x.story("answered")
	x.unit(answered, "pass", "unit")
	x.approve(answered, normalRisk(), map[string]string{"unit/unit": apOther})
	s, _ := x.failedAndAsked(answered, factory.FailureStale, "unit", "unit")
	req := s.Items[answered].CheckWait.Cause
	x.must(x.f.Answer("op", req, "approved", ""))
	s = x.snap()
	if it := s.Items[answered]; it.Station != "approved" || it.Revision != apWork {
		t.Fatalf("an approved answer did not advance the exact revision: %+v", it)
	}
	var ev struct{ Item, Revision, Station, Answer string }
	for _, e := range s.Events {
		if e.Operation == "request.answered" && e.Subject == req {
			x.must(json.Unmarshal([]byte(e.Evidence), &ev))
		}
	}
	if ev.Item != answered || ev.Revision != apWork || ev.Station != "approval" || ev.Answer != "approved" {
		t.Fatalf("request.answered is not scoped to the item and revision: %+v", ev)
	}

	voided := x.story("voided")
	x.unit(voided, "pass", "unit")
	x.approve(voided, normalRisk(), map[string]string{"unit/unit": apOther})
	s, _ = x.failedAndAsked(voided, factory.FailureStale, "unit", "unit")
	req = s.Items[voided].CheckWait.Cause
	x.must(x.f.Return("bob", voided, "a new revision is coming"))
	it, err := x.f.Claim("dev", factory.Claim{Item: voided})
	x.must(err)
	x.must(x.f.Push("dev", voided, it.Lease.Epoch, apWork, apRevC))
	x.must(x.f.PushConfirmed("dev", voided, it.Lease.Epoch, apRevC))
	_, err = x.f.Present("dev", voided, it.Lease.Epoch, apRevC)
	x.must(err)
	x.must(x.f.Answer("op", req, "approved", ""))
	if it := x.snap().Items[voided]; it.Station != "code" || it.Revision == apWork {
		t.Fatalf("an answer for the earlier revision moved the item: %+v", it)
	}
}

func withStations(p kernel.Process, edit func(map[string]kernel.Station)) kernel.Process {
	flow := p.Workflows["delivery"]
	stations := map[string]kernel.Station{}
	for name, st := range flow.Stations {
		stations[name] = st
	}
	edit(stations)
	flow.Stations = stations
	p.Workflows = map[string]kernel.Flow{"delivery": flow}
	return p
}

func TestApprovalAC3AStaleDigestIsFoundWhenAnotherGatePrecedesTheApprovalGate(t *testing.T) {
	t.Parallel()
	proc := withStations(approvalProcess(true, 1, []string{"unit"}, nil), func(st map[string]kernel.Station) {
		a := st["approval"]
		a.Gates = []string{"lint", "approve"}
		st["approval"] = a
	})
	x := newApprovalLedger(t, proc)
	id := x.story("lint before approve")
	x.unit(id, "pass", "unit")
	x.approveAfter(id, normalRisk(), map[string]string{"unit/unit": apOther}, []string{"lint"})
	x.failedAndAsked(id, factory.FailureStale, "unit", "unit")

	followed := x.story("lint before approve, digests current")
	x.unit(followed, "pass", "unit")
	x.approveAfter(followed, normalRisk(), map[string]string{"unit/unit": apDigest}, []string{"lint"})
	s := x.snap()
	rec, _ := s.LastApproval(followed)
	var gates []string
	for _, g := range rec.WorkflowFollowed {
		gates = append(gates, g.Station+"/"+g.Gate)
	}
	if it := s.Items[followed]; it.Station != "approved" || len(rec.ProcessFailures) != 0 || strings.Join(gates, " ") != "unit/unit approval/lint approval/approve" {
		t.Fatalf("a followed workflow with lint before approve: %+v %+v", it, rec)
	}
}

func TestApprovalAC2ARebaseStationRunTwiceUnwindsEveryRebase(t *testing.T) {
	t.Parallel()
	proc := withStations(approvalProcess(true, 1, []string{"unit"}, nil), func(st map[string]kernel.Station) {
		u := st["unit"]
		u.Next = "rebase"
		st["unit"] = u
		st["rebase"] = kernel.Station{Action: "rebase", Failure: "code", Rounds: 3, Next: "approval"}
		a := st["approval"]
		a.Failure = "rebase"
		st["approval"] = a
	})
	x := newApprovalLedger(t, proc)
	id := x.story("rebased twice")
	x.unit(id, "pass", "unit")
	x.must(x.f.RecordRebase(x.snap(), id, factory.Rebase{Station: "rebase", From: apWork, Main: apRevA, Revision: apRevB, Base: apRevA, Merged: true}))
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("not past the first rebase: %+v", it)
	}
	x.must(x.f.Return("bob", id, "main moved again"))
	x.must(x.f.RecordRebase(x.snap(), id, factory.Rebase{Station: "rebase", From: apRevB, Main: apRevC, Revision: apRevC, Base: apRevC, Merged: true}))
	if it := x.snap().Items[id]; it.Station != "approval" || it.Git.Pushed != apRevC {
		t.Fatalf("not past the second rebase: %+v", it)
	}
	x.approve(id, normalRisk(), map[string]string{"unit/unit": apDigest})
	s := x.snap()
	rec, _ := s.LastApproval(id)
	if it := s.Items[id]; it.Station != "approved" || len(rec.ProcessFailures) != 0 || rec.Revision != apRevC {
		t.Fatalf("a story rebased twice did not advance on the agent's approval: %+v %+v", it, rec)
	}
	if len(rec.WorkflowFollowed) != 2 || rec.WorkflowFollowed[0].Station != "unit" || rec.WorkflowFollowed[0].Revision != apWork {
		t.Fatalf("workflow_followed: %+v", rec.WorkflowFollowed)
	}

}
