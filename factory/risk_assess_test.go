package factory

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func assessedInbox(t *testing.T, mode kernel.Mode, levels map[string]kernel.RiskLevel) *Factory {
	t.Helper()
	f := ownedLedger(t)
	flow := storyFlow("delivery", "sto")
	flow.Mode = mode
	flow.Stations["backlog"] = kernel.Station{Gates: []string{"story-shape", "risk"}, Next: "review", Rounds: 3}
	flow.Stations["review"] = kernel.Station{Gates: []string{"approve"}, Next: "done", Failure: "backlog", Rounds: 3}
	flow.Risk.Levels = levels
	p := process(flow)
	p.Shapes = map[string]kernel.Shape{StoryKind: bddShape}
	p.Gates = map[string]kernel.Gate{
		"story-shape": {Kind: "check", Builtin: "fields", Shape: true},
		"risk":        {Kind: kernel.AssessKind, Skill: "riskelle", Roster: "assessors"},
		"approve":     {Kind: "approval", Role: "reviewer"},
	}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"risky-approval": {Mode: "approval", Role: "operator", Version: 1}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

var normalHigh = map[string]kernel.RiskLevel{
	"normal": {AtRaise: kernel.AtRaiseProceed, AtApproval: kernel.AtApprovalProceed},
	"high":   {AtRaise: kernel.AtRaiseReturn, AtApproval: kernel.AtApprovalAndon, Request: "risky-approval", Selection: "high"},
}

func assessmentOf(t *testing.T, f *Factory, id, level string, findings ...string) (*State, Assessment, []ReviewAttempt) {
	t.Helper()
	s := mustState(t, f)
	it := s.Items[id]
	if it.Assessing == nil {
		t.Fatalf("%s does not await an assessment: %+v", id, it)
	}
	out, err := f.PutBlob([]byte("RISK " + level))
	if err != nil {
		t.Fatal(err)
	}
	a := Assessment{Moment: kernel.MomentRaise, Gate: it.Assessing.Gate, Workflow: it.Assessing.Workflow, Level: level,
		Factors: []RiskFactor{{Name: "blast", Level: level, Reason: "kernel paths"}}, Findings: findings,
		Policy: s.Policy.Revision, Base: revA, InboxRevision: it.Assessing.Revision, Digest: it.Assessing.Digest}
	return s, a, []ReviewAttempt{{Agent: "gemini", Family: "google", Session: id + "-s", Prompt: out, Context: out, Output: out, Result: "pass"}}
}

func TestRiskAC1AssessGateKeepsTheStoryUnplacedUntilALevelIsRecorded(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "" || !it.AwaitsAssessment() || it.InboxState() != InboxAssessing || it.Assessing.Gate != "risk" || len(subjectEvents(s, "item.place", r.ID)) != 0 {
		t.Fatalf("placed before its assessment: %+v", it)
	}
	if _, err := f.ApplyPolicy("bob", "", source(mustProcess(t, s), "4444444444444444444444444444444444444444", nil)); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[r.ID]; it.Station != "" || !it.AwaitsAssessment() {
		t.Fatalf("a policy apply placed a story awaiting its assessment: %+v", it)
	}
}

func mustProcess(t *testing.T, s *State) kernel.Process {
	t.Helper()
	p := process(s.Policy.Workflows["delivery"])
	p.Shapes, p.Gates, p.RequestDeclarations = s.Policy.Shapes, s.Policy.Gates, s.Policy.Requests
	return p
}

func TestRiskAC6HighAtRaiseReturnsToTheInboxAndARevisionIsAssessedAgain(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "high", "touches the ledger and the hub", "split the hub part into its own story")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "" || it.InboxState() != InboxReturned || it.Assessing != nil || it.Returned == nil {
		t.Fatalf("a high story at raise was not returned to the inbox: %+v", it)
	}
	text := strings.Join(InboxFindingLines(it.Returned), "\n")
	for _, want := range []string{"risk high at raise", "factor blast high", "split the hub part"} {
		if !strings.Contains(text, want) {
			t.Fatalf("returned findings lack %q:\n%s", want, text)
		}
	}
	for _, other := range s.Items {
		if other.Kind == RequestKind {
			t.Fatalf("a return at raise opened an Andon request: %+v", other)
		}
	}
	as := s.Assessments(r.ID)
	if len(as) != 1 || as[0].Action != ActionReturn || as[0].Moment != kernel.MomentRaise || as[0].Judge != "gemini" || len(subjectEvents(s, OpInboxReturn, r.ID)) != 1 {
		t.Fatalf("risk.assessed: %+v", as)
	}
	res, err := revise(t, f, r.ID, "Given a, when b, then c.", "Given d, when e, then f.")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Item.AwaitsAssessment() || res.Item.Assessing.Revision != 2 || res.Item.Station != "" {
		t.Fatalf("a revision was not assessed again: %+v", res.Item)
	}
	s, a, attempts = assessmentOf(t, f, r.ID, "normal")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[r.ID]; it.Station != "backlog" || it.Assessed.Level != "normal" {
		t.Fatalf("the revision assessed normal was not placed: %+v", it)
	}
}

func TestRiskAC7ProceedPlacesWithTheLevelAndRaisesTheEffectiveRisk(t *testing.T) {
	levels := map[string]kernel.RiskLevel{"normal": {AtRaise: kernel.AtRaiseProceed}, "high": {AtRaise: kernel.AtRaiseProceed, Selection: "high"}}
	f := assessedInbox(t, kernel.Enforce, levels)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "high")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "backlog" || it.Assessed == nil || it.Assessed.Level != "high" || it.Assessed.Selection != "high" {
		t.Fatalf("proceed did not place with the level: %+v", it)
	}
	as := s.Assessments(r.ID)
	if len(as) != 1 || as[0].Action != ActionProceed || as[0].Selection != "high" {
		t.Fatalf("risk.assessed: %+v", as)
	}
	p := kernel.Process{}
	eff := p.EffectiveRisk(kernel.Station{Risk: "medium"}, kernel.RiskSubject{Assessed: it.Assessed.Selection})
	if eff.Risk != "high" || eff.Source != kernel.AssessmentSource {
		t.Fatalf("effective risk: %+v", eff)
	}
}

func TestRiskAC5AWaitOnTheRosterRecordsNoLevel(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "")
	attempts[0].Result, attempts[0].Cause, attempts[0].Reset = "wait", "quota", "2099-01-01T00:00:00Z"
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	it := s.Items[r.ID]
	if !it.AwaitsAssessment() || it.CheckWait == nil || it.CheckWait.Cause != "quota" || len(s.Assessments(r.ID)) != 0 || it.Assessed != nil {
		t.Fatalf("an unavailable judge was not a wait: %+v %+v", it, it.CheckWait)
	}
}

func TestRiskAC5ADefectIsTheHighestLevelAndAWorkflowFailure(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "high")
	a.Defect = "no RISK line"
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	as := s.Assessments(r.ID)
	if len(as) != 1 || as[0].Failure != WorkflowFailure || as[0].Defect != "no RISK line" {
		t.Fatalf("risk.assessed: %+v", as)
	}
	if lines := strings.Join(AssessmentLines(as), "\n"); !strings.Contains(lines, "workflow failure: no RISK line") {
		t.Fatalf("lines: %s", lines)
	}
}

func TestRiskAC9AndonAtApprovalWaitsForAPersonAndAdvancesOrReturns(t *testing.T) {
	for _, answer := range []string{"approved", "rejected: the migration is untested"} {
		f := assessedInbox(t, kernel.Enforce, normalHigh)
		grantPrincipal(t, f, "olive", kernel.Principal{Person: true, Roles: []string{"operator"}})
		r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
		if err != nil {
			t.Fatal(err)
		}
		s, a, attempts := assessmentOf(t, f, r.ID, "normal")
		if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
			t.Fatal(err)
		}
		const rev = "2222222222222222222222222222222222222222"
		var req string
		if err := f.update(func(s *State) error {
			it := s.Items[r.ID]
			it.Station = "review"
			flow := s.Policy.Workflows[it.Workflow]
			results := []CheckResult{{Gate: "approve", Kind: "approval", Result: "pass", Policy: s.Policy.Revision, Revision: rev,
				Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Result: "pass", Risk: &RiskVerdict{Level: "high", Reason: "kernel change"}}}}}
			if action := s.recordApprovalRisk(it, flow, results, false, "", nil); action != ActionAndon {
				t.Fatalf("action %q", action)
			}
			if err := s.openRiskAndon(it, flow, rev, s.Policy.Revision, "gemini", nil); err != nil {
				return err
			}
			req = it.CheckWait.Cause
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		s = mustState(t, f)
		it, q := s.Items[r.ID], s.Items[req]
		if it.Station != "review" || q == nil || q.Andon.Item != r.ID || q.Andon.Revision != rev || q.Andon.Mode != "approval" || q.Andon.Status != "forwarded" {
			t.Fatalf("no Andon request scoped to the item and revision: %+v %+v", it, q)
		}
		as := s.Assessments(r.ID)
		if len(as) != 2 || as[1].Moment != kernel.MomentApproval || as[1].Level != "high" || as[1].Revision != rev || as[1].Action != ActionAndon || it.Assessed.Level != "high" {
			t.Fatalf("approval assessment: %+v", as)
		}
		if err := f.Answer("olive", req, answer, ""); err != nil {
			t.Fatal(err)
		}
		it = mustState(t, f).Items[r.ID]
		switch answer {
		case "approved":
			if it.Station != "done" || !it.Done {
				t.Fatalf("an approved Andon did not advance: %+v", it)
			}
		default:
			if it.Station != "backlog" || it.Rejections["review"] != 1 {
				t.Fatalf("a rejected Andon did not return to the station's return: %+v", it)
			}
			ret := subjectEvents(mustState(t, f), OpReturn, r.ID)
			var ev struct{ Findings []Finding }
			if len(ret) != 1 || json.Unmarshal([]byte(ret[0].Evidence), &ev) != nil || len(ev.Findings) != 1 || !strings.Contains(ev.Findings[0].Text, "untested") {
				t.Fatalf("return: %+v", ret)
			}
		}
	}
}

func TestRiskAC10NoAssessGateAndNoLevelsPlacesAsBefore(t *testing.T) {
	f := gatedInbox(t, kernel.Enforce, 3)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "backlog" || it.Assessing != nil || it.Assessed != nil || len(s.Assessments(r.ID)) != 0 {
		t.Fatalf("a policy without an assess gate assumed an assessment: %+v", it)
	}
	for _, other := range s.Items {
		if other.Kind == RequestKind {
			t.Fatalf("a request was opened: %+v", other)
		}
	}
}

func TestRiskAC10ThreeDeclaredLevelsTakeOnlyTheirOwnActions(t *testing.T) {
	levels := map[string]kernel.RiskLevel{
		"low":      {AtRaise: kernel.AtRaiseProceed},
		"elevated": {AtRaise: kernel.AtRaiseProceed, Selection: "medium"},
		"severe":   {AtRaise: kernel.AtRaiseReturn},
	}
	for level, want := range map[string]string{"low": "backlog", "elevated": "backlog", "severe": "", "unlisted": "backlog"} {
		f := assessedInbox(t, kernel.Enforce, levels)
		r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
		if err != nil {
			t.Fatal(err)
		}
		s, a, attempts := assessmentOf(t, f, r.ID, level)
		if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
			t.Fatal(err)
		}
		s = mustState(t, f)
		it := s.Items[r.ID]
		if it.Station != want || it.Assessed.Level != level || it.Assessed.Selection != levels[level].Selection {
			t.Fatalf("%s: %+v", level, it)
		}
		for _, other := range s.Items {
			if other.Kind == RequestKind {
				t.Fatalf("%s: a request was opened", level)
			}
		}
	}
}
