package factory

import (
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func returnedHigh(t *testing.T) (*Factory, string) {
	t.Helper()
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "high", "split it")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[r.ID]; it.InboxState() != InboxReturned || it.Returned.Round != 1 {
		t.Fatalf("not returned at round 1: %+v", it)
	}
	return f, r.ID
}

func TestRiskAC6RepeatedHighAssessmentsCountAgainstTheStartStationRounds(t *testing.T) {
	f, id := returnedHigh(t)
	res, err := revise(t, f, id, "Given a, when b, then c.", "Given d, when e, then f.")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Item.AwaitsAssessment() || res.Item.Returned == nil || res.Item.InboxState() != InboxAssessing {
		t.Fatalf("a revision awaiting its assessment lost its return round: %+v", res.Item)
	}
	s, a, attempts := assessmentOf(t, f, id, "high", "still too wide")
	if err := f.RecordAssessment(s, id, a, attempts); err != nil {
		t.Fatal(err)
	}
	it := mustState(t, f).Items[id]
	if it.Returned == nil || it.Returned.Round != 2 || it.Station != "" {
		t.Fatalf("a second high assessment did not count round 2: %+v", it.Returned)
	}
	if _, err := revise(t, f, id, "Given a, when b, then c.", "Given g, when h, then i."); err != nil {
		t.Fatal(err)
	}
	s, a, attempts = assessmentOf(t, f, id, "high", "wider again")
	if err := f.RecordAssessment(s, id, a, attempts); err != nil {
		t.Fatal(err)
	}
	if it := mustState(t, f).Items[id]; !it.HeldInInbox() || it.Returned.Round != 3 {
		t.Fatalf("the start station's rounds were never spent: %+v %+v", it.Hold, it.Returned)
	}
}

func TestRiskAC6ParkAndUnparkKeepAnUnrevisedHighStoryReturned(t *testing.T) {
	f, id := returnedHigh(t)
	if err := f.Park("bob", id, "later"); err != nil {
		t.Fatal(err)
	}
	if err := f.Unpark("bob", id, "now"); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[id]
	if it.Station != "" || it.Assessing != nil || it.InboxState() != InboxReturned || len(subjectEvents(s, "item.place", id)) != 0 {
		t.Fatalf("unparking placed or reassessed an unrevised story returned at raise: %+v", it)
	}
}

func approvalAt(t *testing.T, f *Factory, id string) {
	t.Helper()
	s, a, attempts := assessmentOf(t, f, id, "normal")
	if err := f.RecordAssessment(s, id, a, attempts); err != nil {
		t.Fatal(err)
	}
}

func TestRiskAC8TheHighestPanelVoteDecidesTheApprovalLevel(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	approvalAt(t, f, r.ID)
	const rev = "2222222222222222222222222222222222222222"
	if err := f.update(func(s *State) error {
		it := s.Items[r.ID]
		it.Station = "review"
		results := []CheckResult{{Gate: "approve", Kind: "approval", Result: "pass", Policy: s.Policy.Revision, Revision: rev,
			Reviews: []ReviewAttempt{
				{Agent: "gemini", Family: "google", Session: "s1", Result: "pass", Risk: &RiskVerdict{Level: "high", Reason: "kernel", Rank: 1}},
				{Agent: "grok", Family: "xai", Session: "s2", Result: "pass", Risk: &RiskVerdict{Level: "normal", Reason: "fine", Rank: 0}},
			}}}
		if action := s.recordApprovalRisk(it, s.Policy.Workflows[it.Workflow], results, false, "", nil); action != ActionAndon {
			t.Fatalf("a later lower vote overrode the higher one: %q", action)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	as := mustState(t, f).Assessments(r.ID)
	if last := as[len(as)-1]; last.Level != "high" || last.Judge != "gemini" {
		t.Fatalf("%+v", last)
	}
}

func TestRiskAC9ASiblingRejectionRecordsTheApprovalAsRejected(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	approvalAt(t, f, r.ID)
	if err := f.update(func(s *State) error {
		it := s.Items[r.ID]
		it.Station = "review"
		results := []CheckResult{{Gate: "approve", Kind: "approval", Result: "pass", Policy: s.Policy.Revision, Revision: "33",
			Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Result: "pass", Risk: &RiskVerdict{Level: "high", Reason: "kernel", Rank: 1}}}}}
		if action := s.recordApprovalRisk(it, s.Policy.Workflows[it.Workflow], results, true, "", nil); action != ActionRejected {
			t.Fatalf("action %q while a sibling gate refused", action)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	as := mustState(t, f).Assessments(r.ID)
	if last := as[len(as)-1]; last.Action != ActionRejected {
		t.Fatalf("%+v", last)
	}
}

func TestRiskAC11AReusedApprovalVoteIsRecordedOnce(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	approvalAt(t, f, r.ID)
	for range 2 {
		if err := f.update(func(s *State) error {
			it := s.Items[r.ID]
			it.Station = "review"
			results := []CheckResult{{Gate: "approve", Kind: "approval", Result: "pass", Policy: s.Policy.Revision, Revision: "44",
				Reviews: []ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s1", Result: "pass", Reused: true, Risk: &RiskVerdict{Level: "normal", Reason: "ok"}}}}}
			s.recordApprovalRisk(it, s.Policy.Workflows[it.Workflow], results, false, "", nil)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, a := range mustState(t, f).Assessments(r.ID) {
		if a.Moment == kernel.MomentApproval {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("a reused approval vote was recorded %d times", n)
	}
}

func TestRiskAC2RaiserIsTheAgentThatRaisedTheStory(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	grantPrincipal(t, f, "agent:claude", kernel.Principal{Roles: []string{"intake"}})
	r, err := raiseConfirmed(f, "agent:claude", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	p, err := raiseConfirmed(f, "bob", inboxStory(t, "Given x, when y, then z."))
	if err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	if got := s.Raiser(r.ID); got != "claude" {
		t.Fatalf("raiser %q", got)
	}
	if got := s.Raiser(p.ID); got != "" {
		t.Fatalf("a person's story has raiser %q", got)
	}
}

func TestRiskAC2AndAC11ARaiserAndAssessmentsReadFromAReducedState(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	grantPrincipal(t, f, "agent:claude", kernel.Principal{Roles: []string{"intake"}})
	r, err := raiseConfirmed(f, "agent:claude", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "high", "split it")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	reduced := Reduce(mustState(t, f))
	if !reduced.Reduced() || reduced.Events != nil {
		t.Fatalf("the state was not reduced")
	}
	if got := reduced.Raiser(r.ID); got != "claude" {
		t.Fatalf("raiser on a reduced state %q", got)
	}
	if as := reduced.Assessments(r.ID); len(as) != 1 || as[0].Level != "high" || as[0].Moment != kernel.MomentRaise {
		t.Fatalf("assessments on a reduced state: %+v", as)
	}
}
