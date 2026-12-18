package factory

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

var allowedTags = []string{"epic:ledger", "sprint:1", "sprint:2", "surface:cli", PriorityUrgent, PriorityHigh, PriorityLow}

func taggedLedger(t *testing.T) *Factory {
	t.Helper()
	p := trainProcess(kernel.Enforce)
	p.Shapes = map[string]kernel.Shape{StoryKind: {
		Sections: []kernel.Section{{Heading: "Description"}, {Heading: "Acceptance criteria"}},
		Criteria: "Acceptance criteria", Tags: allowedTags}}
	f, _ := trainLedgerOf(t, p)
	for name, roles := range map[string][]string{"orch": {OrchestratorRole}, "op": {"operator"}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles, Person: name == "op"}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func raiseTagged(t *testing.T, f *Factory, title string, tags ...string) string {
	t.Helper()
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: title, Tags: tags,
		Body: "## Description\nAs an operator, I want " + title + ".\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func snapshot(t *testing.T, f *Factory) *State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAC1StoryTagRecordsOneEventAndChangesOnlyTheTags(t *testing.T) {
	f := taggedLedger(t)
	id := raiseTagged(t, f, "tag me", "sprint:1", "surface:cli")
	before := *snapshot(t, f).Items[id]
	for _, actor := range []string{"orch", "op"} {
		it, err := f.TagStory(actor, id, []string{"epic:ledger", PriorityHigh}, []string{"sprint:1"})
		if actor == "op" {
			if err == nil {
				t.Fatal("AC1: a change that changes nothing was recorded")
			}
			continue
		}
		if err != nil {
			t.Fatalf("AC1: %s: %v", actor, err)
		}
		if want := []string{"surface:cli", "epic:ledger", PriorityHigh}; !slices.Equal(it.Tags, want) {
			t.Fatalf("AC1: tags %v, want %v", it.Tags, want)
		}
	}
	if _, err := f.TagStory("op", id, []string{"sprint:2"}, []string{PriorityHigh}); err != nil {
		t.Fatalf("AC1: an operator: %v", err)
	}
	s := snapshot(t, f)
	events := subjectEvents(s, OpStoryTag, id)
	if len(events) != 2 {
		t.Fatalf("AC1: %d story.tag events, want one per change", len(events))
	}
	var first struct{ Added, Removed, Tags []string }
	if err := json.Unmarshal([]byte(events[0].Evidence), &first); err != nil {
		t.Fatal(err)
	}
	if events[0].Actor != "orch" || events[1].Actor != "op" || !slices.Equal(first.Added, []string{"epic:ledger", PriorityHigh}) || !slices.Equal(first.Removed, []string{"sprint:1"}) {
		t.Fatalf("AC1: the event does not name who added and removed what: %+v %+v", events[0], first)
	}
	after := s.Items[id]
	if want := []string{"surface:cli", "epic:ledger", "sprint:2"}; !slices.Equal(after.Tags, want) {
		t.Fatalf("AC1: tags %v, want %v", after.Tags, want)
	}
	if !reflect.DeepEqual(after.Fields, before.Fields) || !reflect.DeepEqual(after.Criteria, before.Criteria) || after.SourceDigest != before.SourceDigest {
		t.Fatalf("AC1: the title, description or criteria changed:\n%+v\n%+v", after, before)
	}
	for _, actor := range []string{"dev", "m1", "nobody"} {
		if _, err := f.TagStory(actor, id, []string{"sprint:1"}, nil); err == nil {
			t.Errorf("AC1: %s without role orchestrator or operator tagged a story", actor)
		}
	}
	if _, err := f.TagStory("bob", id, []string{"sprint:1"}, nil); err != nil {
		t.Errorf("AC1: the owner: %v", err)
	}
}

func TestAC2AShapeRefusedTagIsRefusedAndNothingIsRecorded(t *testing.T) {
	f := taggedLedger(t)
	id := raiseTagged(t, f, "shaped", "surface:cli")
	head := len(snapshot(t, f).Events)
	for _, add := range [][]string{{"colour:blue"}, {"epic:ledger", "not allowed"}, {"sprint:1", ""}} {
		_, err := f.TagStory("orch", id, add, nil)
		if err == nil {
			t.Errorf("AC2: %q was added", add)
		}
	}
	if _, err := f.TagStory("orch", id, []string{"sprint:1"}, []string{"sprint:1"}); err == nil {
		t.Error("AC2: a tag both added and removed")
	}
	s := snapshot(t, f)
	if len(s.Events) != head || !slices.Equal(s.Items[id].Tags, []string{"surface:cli"}) {
		t.Fatalf("AC2: a refused change was recorded: %d events after %d, tags %v", len(s.Events), head, s.Items[id].Tags)
	}
	if _, err := f.TagStory("orch", id, []string{"colour:blue"}, nil); err == nil || !strings.Contains(err.Error(), "story shape") {
		t.Fatalf("AC2: the refusal does not name the shape: %v", err)
	}
}

func TestAC3TheQueueIsPriorityThenAge(t *testing.T) {
	f := taggedLedger(t)
	low := raiseTagged(t, f, "low first", PriorityLow)
	plainOld := raiseTagged(t, f, "plain old", "surface:cli")
	high := raiseTagged(t, f, "high", PriorityHigh)
	urgentLate := raiseTagged(t, f, "urgent late")
	plainNew := raiseTagged(t, f, "plain new")
	urgent := raiseTagged(t, f, "urgent", "epic:ledger", PriorityUrgent)
	if _, err := f.TagStory("orch", urgentLate, []string{PriorityUrgent}, nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range snapshot(t, f).Queue() {
		got = append(got, it.ID)
	}
	if want := []string{urgentLate, urgent, high, plainOld, plainNew, low}; !slices.Equal(got, want) {
		t.Fatalf("AC3: queue %v, want urgent, high, none, low and the oldest first within each: %v", got, want)
	}
	for tags, want := range map[string]int{"": 2, PriorityUrgent: 0, PriorityHigh: 1, PriorityLow: 3, "priority:medium": 2, PriorityLow + "," + PriorityHigh: 1} {
		if got := PriorityRank(strings.Split(tags, ",")); got != want {
			t.Errorf("AC3: rank of %q is %d, want %d", tags, got, want)
		}
	}
}

func TestAC4AFinishedStorysTagsDoNotChange(t *testing.T) {
	f := taggedLedger(t)
	cancelled := raiseTagged(t, f, "cancelled", "surface:cli")
	if err := f.CancelStory("bob", cancelled, "not needed", ""); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "landed early", Origin: "bootstrap", State: StateDone, Revision: strings.Repeat("ab", 20),
		Body: "## Description\nAs an operator, I want it.\n"})
	if err != nil {
		t.Fatal(err)
	}
	head := len(snapshot(t, f).Events)
	for _, id := range []string{cancelled, r.ID} {
		if _, err := f.TagStory("orch", id, []string{PriorityUrgent}, nil); err == nil {
			t.Errorf("AC4: %s's tags changed", id)
		}
		if _, err := f.TagStory("bob", id, nil, []string{"surface:cli"}); err == nil {
			t.Errorf("AC4: the owner changed %s's tags", id)
		}
	}
	if n := len(snapshot(t, f).Events); n != head {
		t.Fatalf("AC4: %d events recorded", n-head)
	}
}

func TestAC6AnAgentHoldingALeaseDoesNotReorderTheQueue(t *testing.T) {
	f := taggedLedger(t)
	if err := f.AddPrincipal("bob", "coder", kernel.Principal{Roles: []string{"developer", OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	id := raiseTagged(t, f, "worked")
	other := raiseTagged(t, f, "queued")
	if _, err := f.TagStory("coder", other, []string{PriorityHigh}, nil); err != nil {
		t.Fatalf("an orchestrator agent holding no lease: %v", err)
	}
	if _, err := f.Claim("coder", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{id, other} {
		_, err := f.TagStory("coder", subject, []string{PriorityUrgent}, nil)
		if err == nil || !strings.Contains(err.Error(), "holds the lease of "+id) {
			t.Errorf("AC6: an agent bound to %s by a lease tagged %s: %v", id, subject, err)
		}
	}
}
