package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func followUpBody(title string) string {
	return "## Description\nAs an operator, I want " + title + ".\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"
}

func raisedEvidence(t *testing.T, s *State, id string) map[string]any {
	t.Helper()
	for _, e := range s.Events {
		if e.Operation == "story.new" && e.Subject == id {
			var ev map[string]any
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			return ev
		}
	}
	t.Fatalf("no story.new for %s", id)
	return nil
}

func assertFollowUp(t *testing.T, ac string, s *State, child, parent string) {
	t.Helper()
	it := s.Items[child]
	if it.FollowUpOf != parent || !slices.Contains(it.Tags, FollowUpTag(parent)) {
		t.Fatalf("%s: %s records follow_up_of %q and tags %v, want %s", ac, child, it.FollowUpOf, it.Tags, parent)
	}
	if !it.AwaitsConfirmation() || it.Station != "" || it.InboxState() != InboxUnconfirmed {
		t.Fatalf("%s: %s does not wait unconfirmed in the inbox: station %q inbox %q", ac, child, it.Station, it.InboxState())
	}
	if ev := raisedEvidence(t, s, child); ev["follow_up_of"] != parent || ev["unconfirmed"] != true {
		t.Fatalf("%s: story.new evidence %v", ac, ev)
	}
}

func TestFollowUpOfAC1AStoryRaisedUnderALeaseFollowsUpTheLeasedStory(t *testing.T) {
	f := taggedLedger(t)
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{"developer", IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	parent := raiseTagged(t, f, "the parent", "surface:cli")
	if _, err := f.Claim("coder", Claim{Item: parent}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("coder", StoryFile{Title: "a gap found mid-story", Body: followUpBody("the gap closed")})
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	assertFollowUp(t, "AC1", s, r.ID, parent)
	if _, err := f.Claim("dev", Claim{Item: r.ID}); err == nil {
		t.Fatalf("AC1: the unconfirmed follow-up %s was claimed", r.ID)
	}
	if _, err := f.ConfirmStory("coder", r.ID); err == nil {
		t.Fatalf("AC1: the worker that raised %s confirmed it", r.ID)
	}
	if _, err := f.ConfirmStory("orch", r.ID); err != nil {
		t.Fatal(err)
	}
	if it := snapshot(t, f).Items[r.ID]; it.AwaitsConfirmation() || it.Station == "" || it.FollowUpOf != parent {
		t.Fatalf("AC1: after confirm %s is at %q, follow_up_of %q", r.ID, it.Station, it.FollowUpOf)
	}
}

func TestFollowUpOfAC2TheDriversReviewFollowUpWaitsForAConfirm(t *testing.T) {
	f := followUpLedger(t)
	id, pres := atReview(t, f, "", "delivery", revB)
	recordReviews(t, f, id,
		review("cold", 2, pres, vote("gemini", "reject", unchangedDoc)),
		review("approve", 2, pres, vote("grok", "pass")))
	land(t, f, id, revD)
	s := snapshot(t, f)
	got := followUps(s)
	if len(got) != 1 {
		t.Fatalf("AC2: %d follow-ups, want 1", len(got))
	}
	child := got[0].ID
	assertFollowUp(t, "AC2", s, child, id)
	if u := s.Items[child].Unconfirmed; u.RaisedBy != "satelle" {
		t.Fatalf("AC2: raised by %q, want the driver (satelle)", u.RaisedBy)
	}
	if _, err := f.Claim("dev", Claim{Item: child}); err == nil {
		t.Fatalf("AC2: a driver claimed the unconfirmed follow-up %s", child)
	}
	if _, err := f.ConfirmStory("bob", child); err != nil {
		t.Fatal(err)
	}
	if it := snapshot(t, f).Items[child]; it.Station != "code" {
		t.Fatalf("AC2: the confirmed follow-up is at %q, want code", it.Station)
	}
	if _, err := f.Claim("dev", Claim{Item: child}); err != nil {
		t.Fatalf("AC2: the confirmed follow-up is not claimed: %v", err)
	}
}

func TestFollowUpOfAC2AFollowUpOfAFollowUpCarriesOnlyItsOwnLink(t *testing.T) {
	f := taggedLedger(t)
	grand := raiseTagged(t, f, "the grandparent")
	parent, err := f.NewStory("bob", StoryFile{Title: "the parent", FollowUpOf: grand, Body: followUpBody("the parent")})
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	fu := reviewFollowUp(kernel.Shape{}, s.Items[parent.ID], revD, FollowUp{Finding: unchangedDoc, Round: 2, Gates: []string{"cold"}, Reviewers: []string{"gemini"}})
	if fu.FollowUpOf != parent.ID {
		t.Fatalf("AC2: the review follow-up names %q, want %s", fu.FollowUpOf, parent.ID)
	}
	if got := withFollowUpTag(fu.Tags, fu.FollowUpOf); !slices.Equal(got, []string{FollowUpTag(parent.ID)}) {
		t.Fatalf("AC2: the follow-up's tags %v carry its parent's link", got)
	}
}

func TestFollowUpOfAC4AnExplicitParentOutsideALeaseLinksTheSameWay(t *testing.T) {
	f := taggedLedger(t)
	parent := raiseTagged(t, f, "the parent")
	r, err := f.NewStory("bob", StoryFile{Title: "raised by the owner", FollowUpOf: parent, Tags: []string{"sprint:1"}, Body: followUpBody("the follow-up")})
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	assertFollowUp(t, "AC4", s, r.ID, parent)
	if !slices.Contains(s.Items[r.ID].Tags, "sprint:1") {
		t.Fatalf("AC4: the raiser's tags were lost: %v", s.Items[r.ID].Tags)
	}
	sh, _ := s.Policy.Shape(StoryKind)
	values := s.Items[r.ID].FieldValues()
	if err := kernel.CheckFields(sh.Checks(values), values); err != nil {
		t.Fatalf("AC4: the shape's tag vocabulary refuses the follow-up link: %v", err)
	}
	for name, st := range map[string]StoryFile{
		"no such story": {Title: "orphan", FollowUpOf: "sto_00000000", Body: followUpBody("orphan")},
		"disagreeing":   {Title: "two", FollowUpOf: parent, Tags: []string{FollowUpTag(r.ID)}, Body: followUpBody("two")},
	} {
		if _, err := f.NewStory("bob", st); err == nil {
			t.Fatalf("AC4: %s was raised", name)
		}
	}
	tagged, err := f.NewStory("bob", StoryFile{Title: "tagged", Tags: []string{FollowUpTag(parent)}, Body: followUpBody("tagged")})
	if err != nil {
		t.Fatal(err)
	}
	assertFollowUp(t, "AC4", snapshot(t, f), tagged.ID, parent)
}

func TestFollowUpOfAC4ARevisionKeepsTheLink(t *testing.T) {
	f := taggedLedger(t)
	parent := raiseTagged(t, f, "the parent")
	other := raiseTagged(t, f, "another")
	r, err := f.NewStory("bob", StoryFile{Title: "follow-up", FollowUpOf: parent, Body: followUpBody("the follow-up")})
	if err != nil {
		t.Fatal(err)
	}
	moved := StoryFile{ID: r.ID, Title: "follow-up", Tags: []string{FollowUpTag(other)}, Body: followUpBody("moved")}
	if _, err := f.ReviseStory("bob", moved, "relink"); err == nil || !strings.Contains(err.Error(), "fixed when it was raised") {
		t.Fatalf("AC4: a revision moved the link: %v", err)
	}
	if _, err := f.ReviseStory("bob", StoryFile{ID: r.ID, Title: "follow-up", Body: followUpBody("reworded")}, "reword"); err != nil {
		t.Fatal(err)
	}
	assertFollowUp(t, "AC4", snapshot(t, f), r.ID, parent)
}

func TestFollowUpOfAC1ANewStoryWithoutLeaseOrParentIsNoFollowUp(t *testing.T) {
	f := taggedLedger(t)
	id := raiseTagged(t, f, "plain")
	it := snapshot(t, f).Items[id]
	if it.FollowUpOf != "" || it.AwaitsConfirmation() || slices.ContainsFunc(it.Tags, IsFollowUpTag) {
		t.Fatalf("AC1: a story raised by the owner outside a lease became a follow-up: %+v", it)
	}
}
