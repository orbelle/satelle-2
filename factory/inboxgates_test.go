package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func gatedInbox(t *testing.T, mode kernel.Mode, rounds int) *Factory {
	t.Helper()
	f := ownedLedger(t)
	flow := storyFlow("delivery", "sto")
	flow.Mode = mode
	flow.Stations["backlog"] = kernel.Station{Gates: []string{"story-shape"}, Next: "done", Rounds: rounds}
	p := process(flow)
	p.Shapes = map[string]kernel.Shape{StoryKind: bddShape}
	p.Gates = map[string]kernel.Gate{"story-shape": {Kind: "check", Builtin: "fields", Shape: true}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	return f
}

const badCriterion = "nothing happens"

func revise(t *testing.T, f *Factory, id string, criteria ...string) (Result, error) {
	t.Helper()
	st := inboxStory(t, criteria...)
	st.ID = id
	return f.ReviseStory("bob", st, "corrected")
}

func TestInboxReturnAC1EnforceFailureStaysInTheInboxWithOrdinalFindings(t *testing.T) {
	f := gatedInbox(t, kernel.Enforce, 3)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c.", badCriterion))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if !it.InInbox() || it.Station != "" || it.Criteria != nil || it.InboxState() != InboxReturned || len(subjectEvents(s, "item.place", r.ID)) != 0 {
		t.Fatalf("not returned to the inbox unplaced: %+v", it)
	}
	ret := it.Returned
	if ret.Round != 1 || ret.Rounds != 3 || ret.Revision != 1 || ret.Digest != it.SourceDigest || len(ret.Findings) != 1 {
		t.Fatalf("returned: %+v", ret)
	}
	finding := ret.Findings[0]
	if finding.Criterion != 2 || finding.Digest != it.SourceDigest || strings.Contains(finding.Text, "AC") || !strings.Contains(finding.Text, "criterion 2") {
		t.Fatalf("finding: %+v", finding)
	}
	returns := subjectEvents(s, OpInboxReturn, r.ID)
	if len(returns) != 1 || strings.Contains(returns[0].Evidence, `"AC2"`) || !strings.Contains(returns[0].Evidence, it.SourceDigest) {
		t.Fatalf("story.return: %+v", returns)
	}
	res, err := revise(t, f, r.ID, "Given a, when b, then c.", badCriterion+" still")
	if err != nil {
		t.Fatal(err)
	}
	if it := res.Item; it.InboxState() != InboxReturned || it.Returned.Round != 2 || it.Returned.Revision != 2 || it.Returned.Digest != it.SourceDigest {
		t.Fatalf("a failing story.revise did not count a round: %+v %+v", it, it.Returned)
	}
	res, err = revise(t, f, r.ID, "Given a, when b, then c.", "Given d, when e, then f.")
	if err != nil {
		t.Fatal(err)
	}
	if it := res.Item; it.Station != "backlog" || it.Returned != nil || len(it.Criteria) != 2 {
		t.Fatalf("a passing revision was not placed: %+v", it)
	}
}

func TestInboxReturnAC2SpentRoundsHoldUntilAnOperatorResumes(t *testing.T) {
	f := gatedInbox(t, kernel.Enforce, 2)
	grantPrincipal(t, f, "olive", kernel.Principal{Person: true, Roles: []string{"operator"}})
	grantPrincipal(t, f, "ian", kernel.Principal{Person: true, Roles: []string{IntakeRole}})
	r, err := raiseConfirmed(f, "bob", inboxStory(t, badCriterion))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := revise(t, f, r.ID, badCriterion+" again"); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if !it.HeldInInbox() || it.InboxState() != InboxHeld || it.Station != "" || len(subjectEvents(s, OpHold, r.ID)) != 1 {
		t.Fatalf("spent rounds did not hold the story in the inbox: %+v", it)
	}
	n := len(s.Events)
	if _, err := revise(t, f, r.ID, "Given a, when b, then c."); err == nil || !strings.Contains(err.Error(), "held in the inbox") {
		t.Fatalf("story.revise of a held story: %v", err)
	}
	if err := f.Resume("ian", r.ID, Resume{Why: "fixed"}); !errors.Is(err, ErrResume) {
		t.Fatalf("resume by an intake-only person: %v", err)
	}
	if len(mustState(t, f).Events) != n {
		t.Fatal("a refused revise or resume recorded an event")
	}
	if err := f.Resume("olive", r.ID, Resume{Why: "the author has the fix"}); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	it = s.Items[r.ID]
	if it.Hold != nil || it.InboxState() != InboxReturned || it.Returned.Round != 0 || len(subjectEvents(s, OpResume, r.ID)) != 1 {
		t.Fatalf("resume did not clear the hold and grant rounds: %+v %+v", it, it.Returned)
	}
	if res, err := revise(t, f, r.ID, badCriterion+" a third time"); err != nil || res.Item.InboxState() != InboxReturned || res.Item.Returned.Round != 1 {
		t.Fatalf("a failing revision after resume did not use the new rounds: %v", err)
	}
	if res, err := revise(t, f, r.ID, "Given a, when b, then c."); err != nil || res.Item.Station != "backlog" {
		t.Fatalf("a passing revision after resume was not placed: %v", err)
	}
}

func TestInboxReturnAC3ObserveRecordsWouldRefuseAndWouldHoldAndPlaces(t *testing.T) {
	f := gatedInbox(t, kernel.Observe, 1)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, badCriterion))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "backlog" || it.InInbox() || len(it.Criteria) != 1 || len(subjectEvents(s, "item.place", r.ID)) != 1 {
		t.Fatalf("observe did not place and freeze the story: %+v", it)
	}
	if it.Returned == nil || len(it.Returned.Findings) != 1 || it.Returned.Findings[0].Criterion != 1 || it.Returned.Mode != string(kernel.Observe) {
		t.Fatalf("findings not on the item: %+v", it.Returned)
	}
	refusals := subjectEvents(s, OpWouldRefuse, r.ID)
	holds := subjectEvents(s, OpWouldHold, r.ID)
	if len(refusals) != 1 || len(holds) != 1 || len(subjectEvents(s, OpInboxReturn, r.ID)) != 0 || it.Hold != nil {
		t.Fatalf("would_refuse %d, would_hold %d, item %+v", len(refusals), len(holds), it)
	}
	var ev struct {
		Findings []InboxFinding `json:"findings"`
		Action   string         `json:"action"`
	}
	if err := json.Unmarshal([]byte(refusals[0].Evidence), &ev); err != nil || len(ev.Findings) != 1 || ev.Action != "hold" || ev.Findings[0].Digest != it.SourceDigest {
		t.Fatalf("would_refuse evidence: %s %v", refusals[0].Evidence, err)
	}
	if _, err := revise(t, f, r.ID, "Given a, when b, then c."); !errors.Is(err, ErrFrozen) {
		t.Fatalf("a story placed in observe is not frozen: %v", err)
	}
}

func TestInboxReturnAC4ApplyGivingTheKindAWorkflowRunsTheStartGates(t *testing.T) {
	f := ownedLedger(t)
	empty := process()
	if _, err := f.ApplyPolicy("bob", "", source(empty, revA, nil)); err != nil {
		t.Fatal(err)
	}
	good, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	bad, err := raiseConfirmed(f, "bob", inboxStory(t, badCriterion))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	if s.Items[good.ID].InboxState() != InboxSubmitted || s.Items[bad.ID].InboxState() != InboxSubmitted {
		t.Fatal("stories no workflow takes do not wait in the inbox")
	}
	flow := storyFlow("delivery", "sto")
	flow.Mode = kernel.Enforce
	flow.Stations["backlog"] = kernel.Station{Gates: []string{"story-shape"}, Next: "done", Rounds: 2}
	p := process(flow)
	p.Shapes = map[string]kernel.Shape{StoryKind: bddShape}
	p.Gates = map[string]kernel.Gate{"story-shape": {Kind: "check", Builtin: "fields", Shape: true}}
	rep, err := f.ApplyPolicy("bob", "", source(p, revB, nil))
	if err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	if it := s.Items[good.ID]; it.Station != "backlog" || len(rep.Placed) != 1 || rep.Placed[0].Item != good.ID {
		t.Fatalf("apply did not place the passing story: %+v %+v", it, rep)
	}
	if it := s.Items[bad.ID]; it.InboxState() != InboxReturned || it.Returned.Round != 1 || len(subjectEvents(s, OpInboxReturn, bad.ID)) != 1 {
		t.Fatalf("apply placed or ignored a story failing its start gates: %+v", it)
	}
}

func TestAC1OrchestratorResumesAStoryHeldInTheInboxRecordedAsItself(t *testing.T) {
	f := gatedInbox(t, kernel.Enforce, 1)
	grantPrincipal(t, f, "orc", kernel.Principal{Roles: []string{OrchestratorRole}})
	grantPrincipal(t, f, "dev", kernel.Principal{Roles: []string{IntakeRole}})
	r, err := raiseConfirmed(f, "bob", inboxStory(t, badCriterion))
	if err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[r.ID]; !it.HeldInInbox() {
		t.Fatalf("spent rounds did not hold the story in the inbox: %+v", it)
	}
	err = f.Resume("dev", r.ID, Resume{Why: "fixed"})
	if !errors.Is(err, ErrResume) || !strings.Contains(err.Error(), "role orchestrator") {
		t.Fatalf("resume by an agent without role orchestrator: %v", err)
	}
	if err := f.Resume("orc", r.ID, Resume{Why: "the author has the fix"}); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	resumes := subjectEvents(s, OpResume, r.ID)
	if it := s.Items[r.ID]; it.Hold != nil || len(resumes) != 1 || resumes[0].Actor != "orc" || resumes[0].ActorKind != "agent" {
		t.Fatalf("resume by the orchestrator: %+v %+v", it, resumes)
	}
}
