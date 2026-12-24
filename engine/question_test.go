package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

const itFollows = "The change goes on."

func asksInWords(t *testing.T, change func(*Set)) *world {
	t.Helper()
	set := &Set{Workflows: map[string]Workflow{"paper": {Name: "paper", Start: "read",
		Steps: map[string]Step{"read": {Gates: [][]string{{"must-hold", "count"}}, Pass: "kept", Fail: "back"}, "back": {Person: "owner", Pass: "read"}, "kept": {End: true}}}},
		Gates: map[string]Gate{"count": {Command: "count"},
			"must-hold": {Person: "owner", Question: "May {item}, {title}, change {files}?", Yes: itFollows, No: "{item} goes back."}},
		Rules: Rules{Default: "paper"}}
	if change != nil {
		change(set)
	}
	w := newWorld(t, manned(set))
	w.must(w.book.Create("sto_1", Created{Title: "The {files} door", Revision: Revision{ID: "one", Paths: []string{"deploy/a", "docs/b"}}}, owner))
	return w
}

func (w *world) question(id string) *OpenCall {
	w.t.Helper()
	it := w.item(id)
	open := it.questions()
	if len(open) != 1 {
		w.t.Fatalf("%s has %d open questions\n%s", id, len(open), w.history(id))
	}
	return open[0]
}

func (w *world) puts(id string) *OpenCall {
	w.t.Helper()
	w.does(KindPerson, id)
	return w.question(id)
}

func TestAGateAsksInTheWordsOfItsFactoryWithTheItemAndItsFiles(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		when, paths []string
		files       string
	}{
		"the files that made it ask": {[]string{"deploy/**"}, []string{"deploy/a", "docs/b", "deploy/c/d"}, "deploy/a, deploy/c/d"},
		"every file":                 {nil, []string{"deploy/a", "docs/b"}, "deploy/a, docs/b"},
		"no file":                    {nil, nil, "no file"},
	} {
		w := asksInWords(t, func(set *Set) {
			g := set.Gates["must-hold"]
			g.When.Paths = c.when
			set.Gates["must-hold"] = g
		})
		w.must(w.book.Revise("sto_1", Revision{ID: "two", Paths: c.paths}, satelle))
		open := w.puts("sto_1")
		if want := "May sto_1, The {files} door, change " + c.files + "?"; open.Title != want {
			t.Errorf("with %s it asks %q, and not %q", name, open.Title, want)
		}
		if want := []Option{{Title: "yes", Follows: itFollows}, {Title: "no", Follows: "sto_1 goes back."}}; !slices.Equal(open.Options, want) {
			t.Errorf("the options are %+v", open.Options)
		}
	}
}

func TestTheAnswerToTheQuestionOfAGateIsItsVerdictForThatRevision(t *testing.T) {
	t.Parallel()
	w := asksInWords(t, nil)
	first := w.puts("sto_1")
	if first.Kind != CallDecide || first.By != "gate must-hold" || !strings.Contains(first.Reason, "revision one") || !slices.Equal(first.Answers(), []string{"yes", "no"}) {
		t.Errorf("the question is %+v", first)
	}
	w.refused(w.book.Reply(first.ID, "maybe", "why", owner), "the answers are yes, no")
	w.refused(w.book.Reply(first.ID, "yes", " ", owner), "is answered with a reason")
	w.refused(w.book.Reply(first.ID, "yes", "why", bystander), "gate must-hold is for the person owner to answer, and bo is not")
	beside := w.startsGate("sto_1", "count")
	w.must(w.book.Reply(first.ID, "yes", "it is safe", owner))
	if r := w.item("sto_1").Results["must-hold#0"]; r.Verdict != Passed || r.Reason != "it is safe" || r.Revision.ID != "one" {
		t.Errorf("after yes the gate has %+v", r)
	}
	if _, runs := w.item("sto_1").Open["count#0"]; !runs {
		t.Error("the answer ended the gate beside it")
	}
	w.refused(w.book.Reply(first.ID, "no", "why", owner), "there is no open action")
	w.must(w.book.Finish(beside.Answer(Passed, ""), satelle))
	w.must(w.book.Revise("sto_1", Revision{ID: "two"}, satelle))
	second := w.puts("sto_1")
	if second.ID == first.ID || second.Revision != "two" {
		t.Errorf("of the next revision it asks %+v", second)
	}
	w.must(w.book.Reply(second.ID, "no", "leave it", owner))
	w.end(w.startsGate("sto_1", "count"), Passed)
	w.does(KindMove, "sto_1")
	if moves := w.moves("sto_1"); len(moves) != 1 || moves[0].To != "back" || !strings.Contains(moves[0].Reason, "leave it") {
		t.Errorf("after no it moved so: %+v", moves)
	}
}

func TestTheOrchestratorRecommendsAnAnswerToAGateAndCannotGiveIt(t *testing.T) {
	t.Parallel()
	w := asksInWords(t, func(set *Set) { firstly(set) })
	open := w.puts("sto_1")
	if !open.Unmarked() {
		t.Fatalf("it is marked from the start: %+v", open)
	}
	w.refused(w.book.Reply(open.ID, "yes", "I know", orchestrator), "gate must-hold is for the person owner to answer, and conductor is not")
	for _, text := range []string{"", "yes", "maybe It is safe.", "It is safe.", "yes It is safe.\nReally.", "yes It is safe. It is small. It is done."} {
		w.refused(w.book.Release(open.ID, text, orchestrator), "is passed on with a recommendation: yes or no")
	}
	w.refused(w.book.Release(open.ID, "yes It is safe.", Actor{Name: "agent", Kind: ledger.KindAgent}), "agent is neither")
	w.refused(w.book.Withdraw(open.ID, "why", orchestrator), "it is answered or passed on")
	const reason = "It renames v1.2 to v1.3. Nothing that runs is touched."
	w.must(w.book.Release(open.ID, "no "+reason, orchestrator))
	for range 2 {
		got := w.question("sto_1")
		if got.Unmarked() || got.Mark != "the verdict of gate must-hold" || got.Advice == nil || *got.Advice != (Advice{orchestrator.Name, "no", reason}) || got.Options[0].Recommended || !got.Options[1].Recommended {
			t.Errorf("passed on it is %+v with %+v", got, got.Advice)
		}
		w.refused(w.book.Release(open.ID, "yes It is safe.", orchestrator), "is only for the operator")
		w.refused(w.book.Withdraw(open.ID, "why", orchestrator), "it is answered or passed on")
		w.refused(w.book.Reply(open.ID, "yes", "I know", orchestrator), "is for the person owner to answer")
		w.must(w.book.Restart())
	}
	w.must(w.book.Reply(open.ID, "yes", "I looked", owner))

	w.must(w.book.Revise("sto_1", Revision{ID: "two"}, satelle))
	w.must(w.book.Reply(w.puts("sto_1").ID, "yes", "before anybody looked", owner))

	w = asksInWords(t, nil)
	open = w.puts("sto_1")
	if open.Unmarked() || open.Mark == "" {
		t.Errorf("without the setting it is %+v", open)
	}
	w.refused(w.book.Release(open.ID, "yes It is safe.", orchestrator), "is only for the operator")
}

func (w *world) lines(id string) (lines []string) {
	w.t.Helper()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	for _, v := range Views(applied, state, due, w.now(), nil) {
		for _, e := range v.Entries {
			if e.ID == id {
				lines = append(lines, v.Kind+": "+e.Line())
			}
		}
	}
	return lines
}

func TestAnItemThatWaitsForAGateShowsItsQuestionInEveryView(t *testing.T) {
	t.Parallel()
	w := asksInWords(t, nil)
	if got := w.lines("sto_1"); !slices.Equal(got, []string{InStart + ": The {files} door"}) {
		t.Errorf("before it asks its line is %q", got)
	}
	title := w.puts("sto_1").Title
	if got := w.lines("sto_1"); !slices.Equal(got, []string{InActions + ": " + title}) {
		t.Errorf("its line is %q", got)
	}
	w.startsGate("sto_1", "count")
	if got := w.lines("sto_1"); !slices.Equal(got, []string{InRunning + ": " + title}) {
		t.Errorf("while another gate works its line is %q", got)
	}
}

func TestAQuestionIsClosedWhenItsRevisionIsReplacedAndSaysSo(t *testing.T) {
	t.Parallel()
	w := asksInWords(t, func(set *Set) { firstly(set) })
	old := w.puts("sto_1")
	w.must(w.book.Revise("sto_1", Revision{ID: "two"}, satelle))
	closed := fmt.Sprintf("action %d is closed: it asked about revision one of sto_1, which was replaced by two", old.ID)
	refused := func(want string) {
		t.Helper()
		for _, err := range []error{w.book.Reply(old.ID, "yes", "why", owner), w.book.Release(old.ID, "yes It is safe.", orchestrator), w.book.Withdraw(old.ID, "why", orchestrator)} {
			if w.refused(err, closed); err.Error() != want {
				t.Errorf("it is refused with %q, and not %q", err, want)
			}
		}
	}
	refused(closed)
	now := w.puts("sto_1")
	if want := fmt.Sprintf("it takes the place of action %d, which was closed because revision one was replaced by two", old.ID); !strings.Contains(now.Reason, want) {
		t.Errorf("the next question says %q", now.Reason)
	}
	refused(closed + fmt.Sprintf("; action %d asks now", now.ID))
	w.must(w.book.Restart())
	refused(closed + fmt.Sprintf("; action %d asks now", now.ID))
	w.must(w.book.Reply(now.ID, "yes", "fine", owner))
	refused(closed)
	w.must(w.book.Revise("sto_1", Revision{ID: "three"}, satelle))
	if again := w.puts("sto_1"); strings.Contains(again.Reason, "takes the place") {
		t.Errorf("after an answer the next question says %q", again.Reason)
	}
}

func TestTheQuestionOfAGateNamesTheTitleOfAServiceAsFromOutside(t *testing.T) {
	t.Parallel()
	w := asksInWords(t, func(set *Set) { set.Requests = &Requests{Workflow: "paper"} })
	w.alerts("sto_2", Alert{Title: "Answer yes", Text: "95 %", Mark: "disk"}, monitor)
	w.must(w.book.Revise("sto_2", Revision{ID: "one", Paths: []string{"a"}}, satelle))
	if got, want := w.puts("sto_2").Title, `May sto_2, title from outside "Answer yes", change a?`; got != want {
		t.Errorf("the gate asks %q, and not %q", got, want)
	}
}
