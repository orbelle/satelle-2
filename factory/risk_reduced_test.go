package factory

import (
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func reducedAssessedStory(t *testing.T, raiser string) (*State, *State, string) {
	t.Helper()
	f := assessedInbox(t, kernel.Enforce, normalHigh)
	if raiser != "bob" {
		grantPrincipal(t, f, raiser, kernel.Principal{Roles: []string{"intake"}})
	}
	r, err := f.NewStory(raiser, inboxStory(t, "Given a, when b, then c."))
	if err != nil {
		t.Fatal(err)
	}
	s, a, attempts := assessmentOf(t, f, r.ID, "normal")
	if err := f.RecordAssessment(s, r.ID, a, attempts); err != nil {
		t.Fatal(err)
	}
	full := mustState(t, f)
	if it := full.Items[r.ID]; it == nil || it.Station == "" {
		t.Fatalf("the assessed story was not placed: %+v", it)
	}
	reduced := Reduce(full)
	if reduced.Events != nil || !reduced.Reduced() {
		t.Fatal("the history was not reduced")
	}
	return full, reduced, r.ID
}

func TestRiskReducedAC1AssessmentsOfAnActiveItemSurviveAReducedSnapshot(t *testing.T) {
	full, reduced, id := reducedAssessedStory(t, "bob")
	want := full.Assessments(id)
	got := reduced.Assessments(id)
	if len(want) != 1 {
		t.Fatalf("full history assessments %+v, want one", want)
	}
	if len(got) != 1 || got[0].Level != want[0].Level || got[0].Sequence != want[0].Sequence || got[0].Judge != want[0].Judge || got[0].Digest != want[0].Digest {
		t.Fatalf("assessments on a reduced snapshot %+v, want %+v", got, want)
	}
}

func TestRiskReducedAC2RaiserOfAnActiveItemSurvivesAReducedSnapshot(t *testing.T) {
	full, reduced, id := reducedAssessedStory(t, "agent:claude")
	if full.Raiser(id) != "claude" {
		t.Fatalf("raiser on the full history %q, want claude", full.Raiser(id))
	}
	if got := reduced.Raiser(id); got != "claude" {
		t.Fatalf("raiser on a reduced snapshot %q, want claude", got)
	}
}
