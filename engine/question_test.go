package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const itFollows = "The change goes on."

func asksInWords(t *testing.T, change func(*Set)) *world {
	t.Helper()
	set := &Set{Workflows: map[string]Workflow{"paper": {Name: "paper", Start: "read",
		Steps:  map[string]Step{"read": {Gates: [][]string{{"must-hold", "count"}}, Pass: "kept", Fail: "back"}, "back": {Person: "owner", Pass: "read"}, "kept": {End: true}, "aside": {End: true}},
		Routes: []Route{{From: []string{"read"}, To: "aside", Gates: [][]string{{"must-hold"}}}}}},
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

func entrusted(t *testing.T, change func(*Set)) *world {
	t.Helper()
	return asksInWords(t, func(set *Set) {
		g := set.Gates["must-hold"]
		g.Orchestrator = true
		set.Gates["must-hold"] = g
		if change != nil {
			change(set)
		}
	})
}

func (w *world) answersOpen(gate string, v Verdict, reason string, by Actor) error {
	return w.book.Finish(w.item("sto_1").Open[key(gate, 0)].Answer(v, reason), by)
}

func TestTheOrchestratorAnswersAGateThatLetsIt(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Set){"alone": nil, "with actions for the orchestrator first": func(set *Set) { firstly(set) }} {
		for answer, verdict := range map[string]Verdict{"yes": Passed, "no": Failed} {
			w := entrusted(t, change)
			open := w.puts("sto_1")
			if !open.Unmarked() || !strings.Contains(open.Reason, "the orchestrator may answer it too") {
				t.Errorf("%s it asks %+v", name, open)
			}
			for _, by := range []Actor{Client("claude", "ann"), {Name: "coder", Kind: ledger.KindAgent}, {Name: Orchestrator, Kind: ledger.KindAgent}, satelle, bystander} {
				if w.book.Reply(open.ID, answer, "I know", by) == nil || w.answersOpen("must-hold", verdict, "I know", by) == nil {
					t.Fatalf("%s of kind %s answers it", by.Name, by.Kind)
				}
			}
			w.refused(w.book.Reply(open.ID, answer, " ", orchestrator), "the orchestrator answers with its reason")
			w.refused(w.answersOpen("must-hold", verdict, " ", orchestrator), "the orchestrator answers with its reason")
			if answer == "yes" {
				w.must(w.book.Reply(open.ID, answer, "it is safe", orchestrator))
			} else {
				w.must(w.answersOpen("must-hold", verdict, "it is safe", orchestrator))
			}
			if r := w.item("sto_1").Results["must-hold#0"]; r.Verdict != verdict || r.Reason != "it is safe" {
				t.Errorf("%s after %s the gate has %+v", name, answer, r)
			}
		}
	}
}

func TestWhoeverAnswersAGateSecondIsToldWhoWasFirst(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		first, second Actor
		answer        string
		verdict       Verdict
		who           string
	}{
		{orchestrator, owner, "yes", Passed, "conductor as orchestrator"},
		{owner, orchestrator, "no", Failed, "ann"},
		{orchestrator, owner, "no", Failed, "conductor as orchestrator"},
	} {
		w := entrusted(t, nil)
		id := w.puts("sto_1").ID
		late := w.item("sto_1").Open["must-hold#0"].Answer(Passed, "I looked")
		w.must(w.book.Reply(id, c.answer, "it is known", c.first))
		told := func() {
			t.Helper()
			want := fmt.Sprintf("action %d is closed: %s answered it first, with %s", id, c.who, c.answer)
			for _, err := range []error{w.book.Reply(id, "yes", "I looked", c.second), w.book.Finish(late, c.second), w.book.Release(id, "yes It is safe.", orchestrator)} {
				if w.refused(err, want); err.Error() != want {
					t.Errorf("it is refused with %q, and not %q", err, want)
				}
			}
		}
		told()
		w.end(w.startsGate("sto_1", "count"), Passed)
		w.does(KindMove, "sto_1")
		told()
		w.must(w.book.Restart())
		told()
		if r := w.moves("sto_1"); len(r) != 1 || (r[0].To == "kept") != (c.verdict == Passed) {
			t.Errorf("after the first answer %s it moved so: %+v", c.answer, r)
		}
	}

	w := entrusted(t, nil)
	first := w.puts("sto_1")
	w.must(w.book.Reply(first.ID, "yes", "it is known", orchestrator))
	w.must(w.book.Revise("sto_1", Revision{ID: "two"}, satelle))
	next := w.puts("sto_1")
	if strings.Contains(next.Reason, "takes the place") {
		t.Errorf("after an answer the next question says %q", next.Reason)
	}
	w.must(w.book.Reply(next.ID, "yes", "this too", owner))
	w.refused(w.book.Reply(first.ID, "no", "I looked", owner), fmt.Sprintf("action %d is closed: conductor as orchestrator answered it first", first.ID))
}

func TestOnceTheOrchestratorPassesOnAGateItMayAnswerOnlyAPersonAnswers(t *testing.T) {
	t.Parallel()
	w := entrusted(t, nil)
	open := w.puts("sto_1")
	w.must(w.book.Release(open.ID, "yes It is safe.", orchestrator))
	for range 2 {
		if got := w.question("sto_1"); got.Mark != "the verdict of gate must-hold" || got.Advice == nil || got.Advice.Answer != "yes" {
			t.Errorf("passed on it is %+v", got)
		}
		w.refused(w.book.Reply(open.ID, "yes", "I know", orchestrator), "is for the person owner to answer, and conductor is not")
		w.refused(w.answersOpen("must-hold", Passed, "I know", orchestrator), "is for the person owner to answer, and conductor is not")
		w.must(w.book.Restart())
	}
	w.must(w.book.Reply(open.ID, "no", "I looked", owner))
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

func guards(t *testing.T, change func(*Gate)) *world {
	t.Helper()
	return asksInWords(t, func(set *Set) {
		read := set.Workflows["paper"].Steps["read"]
		read.Gates = [][]string{{"must-hold"}, {"count"}}
		set.Workflows["paper"].Steps["read"] = read
		g := set.Gates["must-hold"]
		g.When.Paths, g.CarryPaths = []string{"deploy/**"}, true
		if change != nil {
			change(&g)
		}
		set.Gates["must-hold"] = g
	})
}

func changedAs(id string, files ...string) Revision {
	r := Revision{ID: id, Change: "of " + id}
	for _, file := range files {
		of := strings.Fields(file)
		r.Paths, r.Files = append(r.Paths, of[0]), append(r.Files, FileChange{From: of[1], To: of[2], Patch: of[3]})
	}
	return r
}

const guarded, beside = "deploy/a base made patch", "docs/b base made words"

func (w *world) decides(id, answer, note string) *OpenCall {
	w.t.Helper()
	open := w.puts(id)
	w.must(w.book.Reply(open.ID, answer, note, owner))
	return open
}

func (w *world) stoodAt(id string) (events []ledger.Event) {
	for _, e := range w.store.events {
		if e.Operation == OpStood && e.Subject == id {
			events = append(events, e)
		}
	}
	return events
}

func TestAYesStandsWhileTheFilesOfItsGateAreChangedInTheSameWay(t *testing.T) {
	t.Parallel()
	first := changedAs("two", guarded, beside)
	revises := func(all ...Revision) func(*world) {
		return func(w *world) {
			for _, r := range all {
				w.must(w.book.Revise("sto_1", r, satelle))
			}
		}
	}
	whole := changedAs("three", guarded, beside)
	whole.Change = first.Change
	blind := changedAs("three", guarded, beside)
	blind.Files = nil
	for name, c := range map[string]struct {
		gate   func(*Gate)
		then   func(*world)
		stands bool
	}{
		"another file is changed":          {nil, revises(changedAs("three", guarded, "docs/b base other text", "docs/c base made more")), true},
		"the base moved":                   {nil, revises(changedAs("three", "deploy/a moved result patch", beside)), true},
		"it went another way and back":     {nil, revises(changedAs("three", "deploy/a base other patch2"), changedAs("four", guarded)), true},
		"it is changed otherwise":          {nil, revises(changedAs("three", "deploy/a base other patch2", beside)), false},
		"one more is changed":              {nil, revises(changedAs("three", guarded, "deploy/c base made patch", beside)), false},
		"the lines moved on the same base": {nil, revises(changedAs("three", "deploy/a base other patch", beside)), false},
		"it is not known how it changed":   {nil, revises(blind), false},
		"the gate has not the key":         {func(g *Gate) { g.CarryPaths = false }, revises(changedAs("three", guarded)), false},
		"it has carry and another change":  {func(g *Gate) { g.CarryPaths, g.Carry = false, true }, revises(changedAs("three", guarded)), false},
		"it has both and the whole change is the same": {func(g *Gate) { g.Carry = true }, func(w *world) {
			moved := changedAs("three", "deploy/a base other patch", beside)
			moved.Change = first.Change
			w.must(w.book.Revise("sto_1", moved, satelle))
		}, false},
		"the story is worded anew": {nil, func(w *world) {
			w.must(w.book.Reword("sto_1", Created{Title: "another"}, owner))
			w.must(w.book.Revise("sto_1", whole, satelle))
		}, false},
		"the gate is changed": {nil, func(w *world) {
			applied, state := w.fold()
			set := *applied.Sets[state.Items["sto_1"].Version]
			g := set.Gates["must-hold"]
			g.Yes = "It goes on at once."
			set.Gates = map[string]Gate{"count": set.Gates["count"], "must-hold": g}
			_, err := w.book.Apply(&set, owner)
			w.must(err)
			w.must(w.book.Adopt("sto_1", "", "the gate is new", owner))
			w.must(w.book.Revise("sto_1", whole, satelle))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := guards(t, c.gate)
			w.must(w.book.Revise("sto_1", first, satelle))
			asked := w.decides("sto_1", "yes", "it is safe")
			answer := w.store.events[len(w.store.events)-1]
			w.pass(time.Hour)
			c.then(w)
			if !c.stands {
				if again := w.puts("sto_1"); again.ID == asked.ID || len(w.stoodAt("sto_1")) != 0 {
					t.Fatalf("it does not ask again: %+v", again)
				}
				return
			}
			w.does(KindStand, "sto_1")
			r, stood := w.item("sto_1").Results["must-hold#0"], w.stoodAt("sto_1")
			at := answer.At[:19] + "Z"
			if r.Verdict != Passed || r.Revision.ID != w.item("sto_1").Revision.ID || r.Reason != "it is safe" || len(stood) != 1 {
				t.Fatalf("the gate has %+v\n%s", r, w.history("sto_1"))
			}
			if want := fmt.Sprintf("it is safe; stands from answer %d of ann, revision two, %s", answer.Sequence, at); r.Says() != want {
				t.Errorf("it says %q, and not %q", r.Says(), want)
			}
			w.must(with(stood[0], func(a Action) {
				if want := fmt.Sprintf("the yes of ann stands: answer %d for revision two at %s;", answer.Sequence, at); !strings.HasPrefix(a.Reason, want) || a.Gate != "must-hold" || a.Stood.Event != answer.Sequence {
					t.Errorf("the ledger says %q of %+v", a.Reason, a.Stood)
				}
			}))
			w.startsGate("sto_1", "count")
		})
	}

	w := guards(t, nil)
	w.must(w.book.Revise("sto_1", first, satelle))
	w.decides("sto_1", "yes", "it is safe")
	w.must(w.book.Revise("sto_1", changedAs("three", "deploy/a base other patch2"), satelle))
	w.decides("sto_1", "no", "not so")
	w.must(w.book.Revise("sto_1", changedAs("four", "deploy/a base other patch2", beside), satelle))
	open := w.puts("sto_1")
	w.refused(w.book.Reply(open.ID, "yes", "I know", bystander), "is for the person owner to answer, and bo is not")
	w.must(w.book.Revise("sto_1", first, satelle))
	w.does(KindStand, "sto_1")
	w.must(w.book.Reword("sto_1", Created{Title: "another"}, owner))
	w.decides("sto_1", "yes", "still")
	w.must(w.book.Move("sto_1", "aside", "", "stop it", owner))
	w.decides("sto_1", "no", "I changed my mind")
	w.does(KindDecline, "sto_1")
	w.must(w.book.Revise("sto_1", changedAs("five", guarded), satelle))
	w.puts("sto_1")

	w = guards(t, func(g *Gate) { g.Orchestrator = true })
	w.must(w.book.Revise("sto_1", first, satelle))
	w.must(w.book.Reply(w.puts("sto_1").ID, "yes", "it is safe", orchestrator))
	w.must(w.book.Revise("sto_1", changedAs("three", guarded, "docs/b base other text"), satelle))
	w.does(KindStand, "sto_1")
	if r := w.item("sto_1").Results["must-hold#0"]; r.Verdict != Passed || r.Stood == nil || r.Stood.By != orchestrator.Name {
		t.Errorf("of the yes of the orchestrator the gate has %+v", r)
	}
	w.must(w.book.Revise("sto_1", changedAs("four", "deploy/a base other patch2"), satelle))
	w.puts("sto_1")
}

func TestAGateThatAsksAgainNamesTheFilesThatDifferFromTheLastYes(t *testing.T) {
	t.Parallel()
	w := guards(t, nil)
	w.must(w.book.Revise("sto_1", changedAs("two", guarded, "deploy/b base made patch", beside), satelle))
	if first := w.puts("sto_1"); strings.Contains(first.Reason, "last said yes") {
		t.Errorf("the first question says %q", first.Reason)
	}
	w.must(w.book.Reply(w.question("sto_1").ID, "yes", "it is safe", owner))
	said := "\nann last said yes to revision two at " + w.now().Format(time.RFC3339) + "; since then: "
	for _, id := range []string{"three", "four"} {
		w.must(w.book.Revise("sto_1", changedAs(id, "deploy/a base other patch2", "deploy/c base made patch", "docs/b base other text"), satelle))
		again := w.puts("sto_1")
		if want := said + "changed otherwise: deploy/a; changed now and not then: deploy/c; changed then and not now: deploy/b"; !strings.HasSuffix(again.Reason, want) {
			t.Errorf("it asks again with %q, and not %q", again.Reason, want)
		}
		w.must(w.book.Reply(again.ID, "no", "leave it", owner))
	}

	w = guards(t, func(g *Gate) { g.CarryPaths = false })
	w.must(w.book.Revise("sto_1", changedAs("two", guarded), satelle))
	w.decides("sto_1", "yes", "it is safe")
	w.must(w.book.Revise("sto_1", changedAs("three", "deploy/a base other patch2"), satelle))
	if again := w.puts("sto_1"); strings.Contains(again.Reason, "last said yes") {
		t.Errorf("without the key it says %q", again.Reason)
	}
}

func asksAtAStep(t *testing.T, change func(*Set)) *world {
	t.Helper()
	return asksInWords(t, func(set *Set) {
		set.Workflows["paper"].Steps["read"] = Step{Person: "owner", Question: "May {item}, {title}, change {files}?", Yes: itFollows, No: "{item} goes back.",
			When: When{Paths: []string{"deploy/**"}}, Pass: "kept", Fail: "back"}
		if change != nil {
			change(set)
		}
	})
}

func TestAStepAsksInTheWordsOfItsFactoryAndTheAnswerIsItsResult(t *testing.T) {
	t.Parallel()
	for answer, to := range map[string]string{"yes": "kept", "no": "back"} {
		w := asksAtAStep(t, nil)
		open := w.puts("sto_1")
		if want := "May sto_1, The {files} door, change deploy/a?"; open.Kind != CallDecide || open.Title != want {
			t.Errorf("it asks %s %q, and not %q", open.Kind, open.Title, want)
		}
		if want := []Option{{Title: "yes", Follows: itFollows}, {Title: "no", Follows: "sto_1 goes back."}}; !slices.Equal(open.Options, want) {
			t.Errorf("the options are %+v", open.Options)
		}
		if open.Reason != "step read asks about revision one" || open.By != "step read" {
			t.Errorf("%s asks with the reason %q", open.By, open.Reason)
		}
		if got := w.lines("sto_1"); !slices.Equal(got, []string{InActions + ": " + open.Title}) {
			t.Errorf("its line is %q", got)
		}
		w.refused(w.book.Reply(open.ID, "1", "why", owner), "the answers are yes, no")
		w.refused(w.book.Reply(open.ID, answer, " ", owner), "is answered with a reason")
		w.refused(w.book.Reply(open.ID, answer, "why", bystander), "is for the person owner to answer, and bo is not")
		w.must(w.book.Reply(open.ID, answer, "I looked", owner))
		w.does(KindMove, "sto_1")
		if moves := w.moves("sto_1"); len(moves) != 1 || moves[0].To != to || answer == "no" && !strings.Contains(moves[0].Reason, "I looked") {
			t.Errorf("after %s it moved so: %+v", answer, moves)
		}
	}
}

func TestTheQuestionOfAStepWaitsForTheOrchestratorFirst(t *testing.T) {
	t.Parallel()
	w := asksAtAStep(t, func(set *Set) { firstly(set) })
	open := w.puts("sto_1")
	if !open.Unmarked() {
		t.Fatalf("it is marked from the start: %+v", open)
	}
	w.refused(w.book.Reply(open.ID, "yes", "I know", orchestrator), "is for the person owner to answer, and conductor is not")
	w.refused(w.book.Withdraw(open.ID, "why", orchestrator), "it is answered or passed on")
	w.must(w.book.Release(open.ID, "no It is not safe.", orchestrator))
	w.must(w.book.Restart())
	got := w.question("sto_1")
	if got.Unmarked() || got.Mark != "the work of step read" || got.Advice == nil || *got.Advice != (Advice{orchestrator.Name, "no", "It is not safe."}) || !got.Options[1].Recommended {
		t.Errorf("passed on it is %+v with %+v", got, got.Advice)
	}
	w.must(w.book.Reply(open.ID, "yes", "I looked", owner))

	if open = asksAtAStep(t, nil).puts("sto_1"); open.Unmarked() || open.Mark != "the work of step read" {
		t.Errorf("without the setting it is %+v", open)
	}
}

func TestAGateThatTheOrchestratorMayAnswerIsItsAgainOnceItIsTakenBack(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Set){"alone": nil, "with actions for the orchestrator first": func(set *Set) { firstly(set) }} {
		for _, again := range []bool{false, true} {
			w := entrusted(t, change)
			before := w.puts("sto_1")
			w.must(w.book.Release(before.ID, "yes It is safe.", orchestrator))
			w.pass(time.Hour)
			w.takesBack(before.ID)
			if got := w.question("sto_1"); !reflect.DeepEqual(got, before) || !got.Unmarked() {
				t.Errorf("%s: before it was %+v\nand taken back it is %+v", name, before, got)
			}
			if !again {
				w.must(w.book.Reply(before.ID, "yes", "it is safe", orchestrator))
				if r := w.item("sto_1").Results["must-hold#0"]; r.Verdict != Passed {
					t.Errorf("%s: after the answer the gate has %+v", name, r)
				}
				w.refused(w.book.Recall(before.ID, wrongly, orchestrator), "answered it first, with yes")
				continue
			}
			w.must(w.book.Release(before.ID, "no It is not safe.", orchestrator))
			if got := w.question("sto_1"); got.Advice == nil || got.Advice.Answer != "no" || got.Options[0].Recommended || !got.Options[1].Recommended {
				t.Errorf("%s: passed on again it is %+v", name, got)
			}
		}
	}
	for want, w := range map[string]*world{
		"asks for the verdict of gate must-hold, and the orchestrator only recommends": asksInWords(t, func(set *Set) { firstly(set) }),
		"asks for the work of step read, and the orchestrator only recommends":         asksAtAStep(t, func(set *Set) { firstly(set) }),
	} {
		open := w.puts("sto_1")
		w.must(w.book.Release(open.ID, "yes It is safe.", orchestrator))
		w.refused(w.book.Recall(open.ID, wrongly, orchestrator), want)
	}
	w := entrusted(t, nil)
	open := w.puts("sto_1")
	w.refused(w.book.Recall(open.ID, wrongly, orchestrator), "was neither asked nor passed on")
	w.must(w.book.Release(open.ID, "yes It is safe.", keeper))
	w.refused(w.book.Recall(open.ID, wrongly, orchestrator), "was passed on by ann, who is a person")
}
