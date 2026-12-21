package factory

import (
	"strings"
	"testing"
	"time"
)

func holdEvent(t *testing.T, f *Factory, id string) Event {
	t.Helper()
	var held Event
	for _, e := range snap(t, f).ItemEvents(id) {
		if e.Operation == OpHold {
			held = e
		}
	}
	if held.Sequence == 0 {
		t.Fatalf("no hold event on %s", id)
	}
	return held
}

func TestAnswersAC1AResumeOfAJudgesHoldIsRecordedAsAnAnswerToThatHoldWithWhoAndWhen(t *testing.T) {
	f, id := roundsHeld(t)
	held := holdEvent(t, f, id)
	if err := f.Resume("bob", id, Resume{Why: "  the change serves the Postgres database secret  "}); err != nil {
		t.Fatal(err)
	}
	e, _ := resumeEvent(t, f)
	answers := snap(t, f).Answers(id)
	if len(answers) != 1 {
		t.Fatalf("AC1: answers %+v", answers)
	}
	a := answers[0]
	at, err := time.Parse(time.RFC3339Nano, a.At)
	if err != nil || a.At != e.At {
		t.Fatalf("AC1: answer time %q (%v), resume at %q", a.At, err, e.At)
	}
	if a.By != "bob" || a.Text != "the change serves the Postgres database secret" || a.Sequence != e.Sequence || at.IsZero() {
		t.Fatalf("AC1: answer %+v", a)
	}
	if a.Hold != "unit" || a.Station != "update" || a.Cause != ResumeRounds || a.HoldSequence != held.Sequence || a.HoldAt != held.At {
		t.Fatalf("AC1: answer does not name the hold #%d it answers: %+v", held.Sequence, a)
	}
	for _, want := range []string{"by bob", "unit at update (rounds)", "the change serves the Postgres database secret"} {
		if !strings.Contains(a.Line(), want) {
			t.Fatalf("AC1: line %q lacks %q", a.Line(), want)
		}
	}
}

func TestAnswersAC1EveryAnswerIsKeptInOrderEachToItsOwnHold(t *testing.T) {
	f, id := roundsHeld(t)
	first := holdEvent(t, f, id)
	if err := f.Resume("bob", id, Resume{Why: "first answer"}); err != nil {
		t.Fatal(err)
	}
	err := f.update(func(s *State) error {
		it := s.Items[id]
		flow, _ := s.Policy.Workflow(it.Workflow)
		it.Rejections = map[string]int{"update": 2}
		return s.settleFailure(it, flow, flow.Stations["update"], true, 2, resumeFrom, s.Policy.Revision,
			[]map[string]any{{"gate": "unit", "kind": "check"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	second := holdEvent(t, f, id)
	if err := f.Resume("bob", id, Resume{Why: "second answer"}); err != nil {
		t.Fatal(err)
	}
	answers := snap(t, f).Answers(id)
	if len(answers) != 2 || answers[0].Text != "first answer" || answers[1].Text != "second answer" ||
		answers[0].HoldSequence != first.Sequence || answers[1].HoldSequence != second.Sequence || answers[0].Sequence >= answers[1].Sequence {
		t.Fatalf("AC1: answers %+v (holds #%d, #%d)", answers, first.Sequence, second.Sequence)
	}
}
