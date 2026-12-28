package engine

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) asksOther(factory, text string, by Actor) uint64 {
	w.t.Helper()
	mark, err := ledger.NewID("que", nil)
	w.must(err)
	n, err := w.book.AskFactory(mark, AskedOther{Factory: factory, Title: text, Text: text}, by)
	w.must(err)
	return n
}

func (w *world) heard() (answers []uint64) {
	w.t.Helper()
	_, state := w.fold()
	for _, a := range Unread(state) {
		for _, h := range a.Answers {
			answers = append(answers, h.ID)
		}
	}
	return answers
}

func TestOnlyAPersonWithChangeOrTheOrchestratorAsksAnotherFactory(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	asks := func(by Actor) error {
		_, err := w.book.AskFactory("que_1", AskedOther{Factory: "north", Title: "Which", Text: "Which lamp?"}, by)
		return err
	}
	for _, by := range []Actor{w.person("only-change"), orchestrator} {
		number := w.asksOther("north", "Which lamp?", by)
		w.refused(w.book.ReadAnswer(number, w.person("cy")), "this needs the right change")
		w.must(w.book.ReadAnswer(number, by))
	}
	_, was := w.fold()
	w.refused(asks(w.person("cy")), "this needs the right change")
	w.refused(asks(w.person("but-change")), "this needs the right change")
	w.refused(asks(Actor{Name: "coder", Kind: ledger.KindAgent}), "coder has no role")
	w.refused(asks(Client("Claude for ann", "ann")), "Claude for ann is neither")
	w.refused(asks(satelle), satelle.Name+" is neither")
	if _, now := w.fold(); len(was.Asks) != 0 || len(now.Asks) != 0 {
		t.Errorf("these questions are kept: %+v", now.Asks)
	}
}

func TestAnAnswerIsListedUntilItIsReadAndALaterOneAgain(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	question := w.asksOther("north", "Which lamp?", orchestrator)
	first, second := Heard{Text: "The red one", At: w.now()}, Heard{Text: "Or the blue one", At: w.now()}
	hears := func(all ...Heard) {
		t.Helper()
		w.must(w.book.HearAnswers(question, all, satelle))
	}
	hears(first)
	hears(first)
	listed := w.heard()
	if len(listed) != 1 {
		t.Fatalf("an answer that was heard twice is listed as %v", listed)
	}
	w.refused(w.book.ReadAnswer(question, orchestrator), "which is not marked as read yet")
	w.must(w.book.ReadAnswer(listed[0], orchestrator))
	hears(first)
	if again := w.heard(); len(again) != 0 {
		t.Errorf("an answer that was read is listed: %v", again)
	}
	hears(first, second)
	later := w.heard()
	if len(later) != 1 || later[0] == listed[0] {
		t.Fatalf("after a later answer these are listed: %v", later)
	}
	w.must(w.book.ReadAnswer(later[0], orchestrator))
	w.must(w.book.ReadAnswer(question, orchestrator))
	hears(first, second, Heard{Text: "Too late", At: w.now()})
	if _, state := w.fold(); len(state.Asks) != 0 {
		t.Errorf("a question that was ended is kept: %+v", state.Asks)
	}
	w.refused(w.book.ReadAnswer(question, orchestrator), "there is no open question")
}

func TestAnAnswerOfAnotherFactoryMovesAndAnswersNothing(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	_, err := w.book.Ask("plain", *toAllow(), w.person("ann"))
	w.must(err)
	allDue := func() []Action {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		return all
	}
	question := w.asksOther("north", "May we?", orchestrator)
	due := allDue()
	_, before := w.fold()
	if before.Items["plain"].Call == nil || len(before.Items["signed"].Open) == 0 {
		t.Fatal("no permission and no gate waits for a person")
	}
	w.must(w.book.HearAnswers(question, []Heard{{Text: "yes, always", At: w.now().Add(-time.Hour)}}, satelle))
	_, after := w.fold()
	if !slices.Equal(after.Order, before.Order) || !reflect.DeepEqual(after.Items, before.Items) || !reflect.DeepEqual(allDue(), due) {
		t.Errorf("after the answer this is due:\n%+v\nand before it was\n%+v", allDue(), due)
	}
	if len(w.heard()) != 1 {
		t.Error("the answer is not listed")
	}
}
