package factory

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestRiskFollowupAC1ARevisionThatFailsTheShapeGateStopsAwaitingItsAssessment(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	_, stale, attempts := assessmentOf(t, f, r.ID, "normal")
	if _, err := revise(t, f, r.ID, "Given a, when b, then c.", badCriterion); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	it := s.Items[r.ID]
	if it.Station != "" || it.InboxState() != InboxReturned || it.Assessing != nil || it.CheckWait != nil || it.AwaitsAssessment() || it.Returned == nil {
		t.Fatalf("a revision failing the enforced shape gate still awaits its assessment: state %q %+v", it.InboxState(), it)
	}
	err = f.RecordAssessment(s, r.ID, stale, attempts)
	if !errors.Is(err, errChanged) {
		t.Fatalf("an assessment of the earlier revision was recorded: %v", err)
	}
	s = mustState(t, f)
	if it := s.Items[r.ID]; it.Station != "" || it.Assessed != nil || len(s.Assessments(r.ID)) != 0 || len(subjectEvents(s, "item.place", r.ID)) != 0 {
		t.Fatalf("a shape-failed story was placed by a stale assessment: %+v", it)
	}
}

func TestRiskFollowupAC1AStaleAssessingDigestIsRefused(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	r, err := raiseConfirmed(f, "bob", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "normal")
	if err := f.update(func(s *State) error {
		s.touch(r.ID)
		s.Items[r.ID].SourceDigest = "0000000000000000000000000000000000000000000000000000000000000000"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s = mustState(t, f)
	if err := f.RecordAssessment(s, r.ID, a, attempts); !errors.Is(err, errChanged) {
		t.Fatalf("an assessment whose pending digest is not the story's was recorded: %v", err)
	}
	if it := mustState(t, f).Items[r.ID]; it.Station != "" || it.Assessed != nil {
		t.Fatalf("placed on a stale pending digest: %+v", it)
	}
}

func TestRiskFollowupAC2AssessmentsAndRaiserReadAReducedHistory(t *testing.T) {
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	grantPrincipal(t, f, "agent:claude", kernel.Principal{Roles: []string{"intake"}})
	r, err := raiseConfirmed(f, "agent:claude", inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "normal")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	full := mustState(t, f)
	if it := full.Items[r.ID]; it.Station != "backlog" {
		t.Fatalf("not placed: %+v", it)
	}
	reduced := Reduce(full)
	if reduced.Events != nil || !reduced.Reduced() {
		t.Fatal("the history was not reduced")
	}
	want := full.Assessments(r.ID)
	got := reduced.Assessments(r.ID)
	if len(want) != 1 || len(got) != len(want) || got[0].Level != "normal" || got[0].Sequence != want[0].Sequence || got[0].Judge != want[0].Judge {
		t.Fatalf("assessments on a reduced history: %+v, want %+v", got, want)
	}
	if full.Raiser(r.ID) != "claude" || reduced.Raiser(r.ID) != "claude" {
		t.Fatalf("raiser on a reduced history %q, full %q", reduced.Raiser(r.ID), full.Raiser(r.ID))
	}
}
