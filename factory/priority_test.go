package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func opEvents(s *State, ops ...string) []Event {
	var out []Event
	for _, e := range s.Events {
		if slices.Contains(ops, e.Operation) {
			out = append(out, e)
		}
	}
	return out
}

func queueIDs(s *State) []string {
	var out []string
	for _, it := range s.Queue() {
		out = append(out, it.ID)
	}
	return out
}

func TestAC1PrioritySetOnATagRecordsOneEventNamingTheTagLevelAndWho(t *testing.T) {
	f := taggedLedger(t)
	a := raiseTagged(t, f, "first of the epic", "epic:ledger")
	b := raiseTagged(t, f, "second of the epic", "epic:ledger", "sprint:1")
	before := snapshot(t, f).Sequence
	for _, actor := range []string{"orch", "op"} {
		level := map[string]string{"orch": "high", "op": "urgent"}[actor]
		p, err := f.SetTagPriority(actor, "epic:ledger", level)
		if err != nil {
			t.Fatalf("AC1: %s: %v", actor, err)
		}
		if p.Level != level || p.By != actor {
			t.Fatalf("AC1: %s set %+v", actor, p)
		}
	}
	s := snapshot(t, f)
	if s.Sequence != before+2 {
		t.Fatalf("AC1: two settings wrote %d events, want one each", s.Sequence-before)
	}
	events := opEvents(s, OpPrioritySet)
	if len(events) != 2 {
		t.Fatalf("AC1: %d priority.set events", len(events))
	}
	var named struct{ Tag, Level string }
	if err := json.Unmarshal([]byte(events[1].Evidence), &named); err != nil {
		t.Fatal(err)
	}
	if named.Tag != "epic:ledger" || named.Level != "urgent" || events[1].Actor != "op" || events[1].Subject != "" {
		t.Fatalf("AC1: the event names %+v by %s about %q", named, events[1].Actor, events[1].Subject)
	}
	for _, e := range s.Events[before:] {
		if e.Subject == a || e.Subject == b {
			t.Fatalf("AC1: an event per story: %+v", e)
		}
	}
	if got := s.TagPriorities["epic:ledger"]; got.Level != "urgent" || got.By != "op" {
		t.Fatalf("AC1: the tag's priority is %+v", got)
	}
}

func TestAC1PrioritySetIsRefusedWithoutTheRoleOrForABadTagOrLevel(t *testing.T) {
	f := taggedLedger(t)
	raiseTagged(t, f, "in the epic", "epic:ledger")
	if err := f.AddPrincipal("bob", "rev", kernel.Principal{Roles: []string{"reviewer"}, Person: true}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f).Sequence
	for _, c := range []struct{ actor, tag, level, want string }{
		{"rev", "epic:ledger", "high", "lacks role orchestrator or operator, which priority set needs"},
		{"nobody", "epic:ledger", "high", "is not declared"},
		{"op", "epic:ledger", "soon", "is not one of urgent, high, low"},
		{"op", "priority:high", "urgent", "is a priority itself"},
		{"op", "epic ledger", "high", "must be a plain name"},
	} {
		if _, err := f.SetTagPriority(c.actor, c.tag, c.level); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AC1: %s setting %s %s: %v, want %q", c.actor, c.tag, c.level, err, c.want)
		}
	}
	if _, err := f.SetTagPriority("op", "epic:ledger", "priority:high"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetTagPriority("orch", "epic:ledger", "high"); err == nil || !strings.Contains(err.Error(), "nothing changes") {
		t.Errorf("AC1: setting the same level again: %v", err)
	}
	if s := snapshot(t, f); s.Sequence != before+1 {
		t.Fatalf("AC1: refusals wrote %d events", s.Sequence-before-1)
	}
}

func TestAC2AStorysPriorityIsTheHighestOfItsOwnTagAndItsTagsPriorities(t *testing.T) {
	f := taggedLedger(t)
	lowInEpic := raiseTagged(t, f, "low but in the epic", PriorityLow, "epic:ledger")
	plain := raiseTagged(t, f, "plain")
	urgentInSprint := raiseTagged(t, f, "urgent in the low sprint", PriorityUrgent, "sprint:2")
	inSprint := raiseTagged(t, f, "in the low sprint", "sprint:2")
	inBoth := raiseTagged(t, f, "in both", "sprint:2", "epic:ledger")
	highOwn := raiseTagged(t, f, "high on its own", PriorityHigh)
	for tag, level := range map[string]string{"epic:ledger": "urgent", "sprint:2": "low"} {
		if _, err := f.SetTagPriority("op", tag, level); err != nil {
			t.Fatal(err)
		}
	}
	s := snapshot(t, f)
	for id, want := range map[string]string{lowInEpic: "urgent", plain: NoPriority, urgentInSprint: "urgent", inSprint: "low", inBoth: "urgent", highOwn: "high"} {
		if got := PriorityName(s.PriorityOf(s.Items[id])); got != want {
			t.Errorf("AC2: %s has priority %s, want %s", s.Items[id].Fields["title"], got, want)
		}
	}
	want := []string{lowInEpic, urgentInSprint, inBoth, highOwn, plain, inSprint}
	if got := queueIDs(s); !slices.Equal(got, want) {
		t.Fatalf("AC2: queue %v, want priority then age %v", got, want)
	}
}

func TestAC3AStoryRaisedAfterThePriorityTakesTheTagsPriority(t *testing.T) {
	f := taggedLedger(t)
	older := raiseTagged(t, f, "older, no tag")
	if _, err := f.SetTagPriority("orch", "sprint:1", "high"); err != nil {
		t.Fatal(err)
	}
	later := raiseTagged(t, f, "raised after the priority", "sprint:1")
	s := snapshot(t, f)
	if got := PriorityName(s.PriorityOf(s.Items[later])); got != "high" {
		t.Fatalf("AC3: the later story has priority %s", got)
	}
	if got := queueIDs(s); !slices.Equal(got, []string{later, older}) {
		t.Fatalf("AC3: queue %v, want the later story first", got)
	}
}

func TestAC4PriorityRowsCountOpenStoriesAndClearFallsBack(t *testing.T) {
	f := taggedLedger(t)
	plain := raiseTagged(t, f, "plain and oldest")
	first := raiseTagged(t, f, "in the sprint", "sprint:1")
	second := raiseTagged(t, f, "also in the sprint", "sprint:1", "epic:ledger")
	cancelled := raiseTagged(t, f, "cancelled in the sprint", "sprint:1")
	if err := f.CancelStory("bob", cancelled, "not needed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetTagPriority("op", "sprint:1", "urgent"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetTagPriority("orch", "epic:ledger", "low"); err != nil {
		t.Fatal(err)
	}
	rows := snapshot(t, f).TagPriorityRows()
	want := []TagPriorityRow{{Tag: "epic:ledger", Level: "low", By: "orch", Open: 1}, {Tag: "sprint:1", Level: "urgent", By: "op", Open: 2}}
	if len(rows) != len(want) {
		t.Fatalf("AC4: rows %+v", rows)
	}
	for i := range want {
		rows[i].At = ""
		if rows[i] != want[i] {
			t.Errorf("AC4: row %d is %+v, want %+v", i, rows[i], want[i])
		}
	}
	before := snapshot(t, f).Sequence
	if _, err := f.ClearTagPriority("op", "sprint:1"); err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	if s.Sequence != before+1 || len(opEvents(s, OpPriorityClear)) != 1 {
		t.Fatalf("AC4: clear wrote %d events", s.Sequence-before)
	}
	if e := opEvents(s, OpPriorityClear)[0]; e.Actor != "op" || !strings.Contains(e.Evidence, `"tag":"sprint:1"`) {
		t.Fatalf("AC4: the clear event %+v", e)
	}
	if got, want := queueIDs(s), []string{plain, first, cancelled, second}; !slices.Equal(got, want) {
		t.Fatalf("AC4: after clear the queue is %v, want the order to fall back to %v", got, want)
	}
	if _, err := f.ClearTagPriority("op", "sprint:1"); err == nil || !strings.Contains(err.Error(), "has no priority") {
		t.Fatalf("AC4: clearing twice: %v", err)
	}
	if rows := snapshot(t, f).TagPriorityRows(); len(rows) != 1 || rows[0].Tag != "epic:ledger" {
		t.Fatalf("AC4: rows after clear %+v", rows)
	}
}

func TestAC5StoryPriorityChangeReplacesItsOwnPriorityTag(t *testing.T) {
	it := &Item{Tags: []string{"epic:ledger", PriorityLow, PriorityUrgent}}
	add, rm := StoryPriorityChange(it, "high")
	if !slices.Equal(add, []string{PriorityHigh}) || !slices.Equal(rm, []string{PriorityLow, PriorityUrgent}) {
		t.Fatalf("AC5: add %v rm %v", add, rm)
	}
	add, rm = StoryPriorityChange(it, "")
	if len(add) != 0 || !slices.Equal(rm, []string{PriorityLow, PriorityUrgent}) {
		t.Fatalf("AC5: clearing: add %v rm %v", add, rm)
	}
}
