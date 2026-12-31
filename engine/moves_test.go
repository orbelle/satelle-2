package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

func moving(c *Call, moves ...string) *Call {
	for i := 0; i < len(moves); i += 2 {
		c.Moves = append(c.Moves, CallMove{Answer: moves[i], To: moves[i+1]})
	}
	return c
}

func TestAnActionWhoseMoveHasNoRouteFromWhereTheItemStandsIsRefusedWithTheStepsThatThereAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	refuses := func(to, want string) {
		t.Helper()
		_, err := w.book.Ask("sto_1", *moving(toDo(), "done", to), orchestrator)
		w.refused(err, want)
	}
	for _, to := range []string{"plan", "nowhere", Prior} {
		refuses(to, "the workflow has no route for sto_1 from code to "+to+": from there it leads to blocked, cancelled")
	}
	w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
	refuses("plan", "from blocked to plan: from there it leads to code, cancelled")
	w.asks("sto_1", moving(toDo(), "done", "code"))

	w.create("sto_2", Created{})
	w.reports["coder"] = []Report{{Call: moving(toDecide(), "1", "plan")}, {Verdict: Cannot, Reason: "enough"}}
	w.settle()
	if moves := w.moves("sto_2"); len(moves) == 0 || !strings.HasSuffix(moves[0].Reason, "from code to plan: from there it leads to blocked, cancelled") {
		t.Errorf("the step that asked for it went so: %+v", moves)
	}
}

func TestAnAnswerThatNamesAMoveMovesTheItemInTheNameOfWhoGaveIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
	w.asks("sto_1", moving(toDo(), "done", "code"))
	action, before := w.called("sto_1").ID, len(w.of("sto_1"))
	w.must(w.book.Reply(action, "done", "it is signed", owner))
	events := w.of("sto_1")
	last := events[len(events)-1]
	if len(events) != before+1 || last.Operation != OpMoved || last.Actor != owner.Name || last.ActorKind != ledger.KindPerson {
		t.Fatalf("one answer is recorded so\n%s", w.history("sto_1"))
	}
	it := w.item("sto_1")
	if want := fmt.Sprintf(`answered action %d, "Approve it", with done: it is signed`, action); it.Step != "code" || it.Last.Reason != want || it.Last.By != owner.Name {
		t.Errorf("it is at %s, moved by %s: %s", it.Step, it.Last.By, it.Last.Reason)
	}
	if r := it.Replied; r == nil || r.ID != action || r.Step != "code" || r.Answer != "done" || r.Note != "it is signed" || r.By != owner.Name || r.Call.Title != "Approve it" {
		t.Errorf("the next step is given %+v", r)
	}
	w.refused(w.book.Reply(action, "cannot", "no", orchestrator), "ann answered it first, with done")
	w.keepsAnswer(last.Sequence, "sto_1 moved to code")
	dealt, err := Dealt(events, 5)
	w.must(err)
	if len(dealt) != 1 || dealt[0].ID != action || dealt[0].Answer != "done" || dealt[0].Call.Title != "Approve it" || dealt[0].By != owner.Name {
		t.Errorf("a reviewer is given %+v", dealt)
	}
}

func TestOnlyWhomTheWorkflowLetsMoveGivesAnAnswerThatMoves(t *testing.T) {
	t.Parallel()
	agent := Actor{Name: "coder", Kind: ledger.KindAgent}
	owners := []string{"delivery.toml", "from = [\"blocked\"]\nto = \"@prior\"", onlyAPerson}
	parked := func(set *Set, call *Call) *world {
		w := newWorld(t, set)
		w.create("sto_1", Created{})
		w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
		_, err := w.book.Ask("sto_1", *call, keeper)
		w.must(err)
		return w
	}
	refuses := func(w *world, by Actor, want string) {
		t.Helper()
		action := w.called("sto_1").ID
		w.refused(w.book.Reply(action, "done", "I say so", by), want)
		applied, state := w.fold()
		if _, err := Goes(applied, state, "sto_1", "done", by); err == nil {
			t.Errorf("%s is told that the answer is one to give", by.Name)
		}
		if open := w.called("sto_1"); open.ID != action || w.item("sto_1").Step != "blocked" {
			t.Errorf("after %s the item is at %s with %+v", by.Name, w.item("sto_1").Step, open)
		}
	}
	call := func() *Call { return moving(toDo(), "done", "code") }

	w := parked(firstly(startingAt(t, "code", owners...)), call())
	refuses(w, bystander, "is for owner, and bo is not one")
	refuses(w, orchestrator, "is for owner, and conductor is not one")
	refuses(w, agent, "is answered by the operator")
	w.must(w.book.Reply(w.called("sto_1").ID, "cannot", "no key", bystander))

	w = parked(firstly(startingAt(t, "code", "delivery.toml", parks, parks+"for = \"person\"\n")), call())
	refuses(w, orchestrator, "for a person to move it, and conductor is not one")
	w.must(w.book.Reply(w.called("sto_1").ID, "done", "", bystander))
	w.at("sto_1", "code")

	w = parked(firstly(startingAt(t, "code")), call())
	w.must(w.book.Reply(w.called("sto_1").ID, "done", "it is signed", orchestrator))
	if it := w.item("sto_1"); it.Step != "code" || it.Last.By != orchestrator.Name || !it.Replied.Orchestrator {
		t.Errorf("on a route that is open to it the orchestrator leaves it at %s", it.Step)
	}

	set := startingAt(t, "code")
	set.Roles = map[string][]string{"owner": {RightSee, RightChange, RightAnswer, RightManage}, "judge": {RightSee, RightAnswer}}
	set.People = map[string][]string{"ann": {"owner"}, "bo": {"judge"}}
	w = parked(set, call())
	judge := Actor{Name: "bo", Kind: ledger.KindPerson, Roles: []string{"judge"}}
	refuses(w, judge, "this needs the right "+RightChange)
	w.must(w.book.Reply(w.called("sto_1").ID, "cannot", "no key", judge))
}

func TestAnActionWhoseMoveCannotBeMadeStaysOpenAndSaysWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
	w.asks("sto_1", moving(toDecide(), "1", "cancelled", "2", "code"))
	w.must(w.book.Release(w.called("sto_1").ID, "the key", keeper))
	before := w.called("sto_1")
	w.pause("sto_1")
	w.refused(w.book.Reply(before.ID, "2", "", owner), "is on hold: take it off first")
	w.unpause("sto_1")
	w.reports["cancel-review"] = []Report{{Verdict: Failed, Reason: "the cargo is aboard"}, {Verdict: Passed}}
	w.must(w.book.Reply(before.ID, "1", "she leaks", owner))
	if it := w.item("sto_1"); it.Step != "blocked" || it.Request == nil || it.Call != nil || it.Given[0].Over != "sto_1 asked for the move to cancelled" {
		t.Fatalf("the answer does not wait for its gate: %+v", it)
	}
	_, err := w.book.Ask("sto_1", *toDo(), orchestrator)
	w.refused(err, "the gates of that move are judged first")
	w.refused(w.book.Reply(before.ID, "2", "", owner), "ann answered it first, with 1: the red one")
	w.settle()
	it := w.item("sto_1")
	if after := w.called("sto_1"); after.ID != before.ID || after.Mark != before.Mark || after.For != ForPerson || !strings.Contains(it.Declined, "the cargo is aboard") || it.Replied != nil {
		t.Fatalf("after its gate failed it is %+v, declined: %s, and has %+v", after, it.Declined, it.Replied)
	}
	if dealt, err := Dealt(w.of("sto_1"), 5); err != nil || len(dealt) != 0 {
		t.Errorf("an answer that was undone is dealt: %+v %v", dealt, err)
	}
	w.must(w.book.Reply(before.ID, "1", "she sinks", owner))
	w.until("sto_1", "cancelled")

	gates := []string{byRoute, "", "[[route]]", asked + "[[route]]"}
	y := newYard(t, 0, gates...)
	y.applies(manned(lineSet(t, gates...)))
	y.raise("one")
	_, err = y.book.Ask("one", *moving(toDo(), "done", "yard"), keeper)
	y.must(err)
	action := y.called("one").ID
	y.must(y.book.Reply(action, "done", "", owner))
	y.settle()
	if y.item("one").Request == nil {
		t.Fatalf("it does not wait for room\n%s", y.history("one"))
	}
	y.must(y.book.Reword("one", Created{Title: "another"}, owner))
	if open := y.called("one"); open.ID != action || y.item("one").Request != nil || y.item("one").Replied != nil {
		t.Errorf("after new words it is %+v", open)
	}

	full := newWorld(t, manned(holding(t, "factory.toml", "[depends]", tight)))
	for _, id := range []string{"sto_1", "sto_2"} {
		full.create(id, Created{})
		full.settle()
	}
	full.asks("sto_2", moving(toDo(), "done", "backlog"))
	full.approve("sto_1")
	action = full.called("sto_2").ID
	full.refused(full.book.Reply(action, "done", "", owner), "no place at backlog")
	if open := full.called("sto_2"); open.ID != action {
		t.Errorf("without room the action is %+v", open)
	}
}

func TestAnAnswerThatMovesToAnEndIsTakenOnHold(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.asks("sto_1", moving(toDecide(), "1", "cancelled"))
	w.must(w.book.Release(w.called("sto_1").ID, "the key", keeper))
	action := w.called("sto_1").ID
	w.pause("sto_1")
	w.reports["cancel-review"] = []Report{{Verdict: Failed, Reason: "the cargo is aboard"}, {Verdict: Passed}}
	w.must(w.book.Reply(action, "1", "she leaks", owner))
	w.settle()
	if it := w.item("sto_1"); w.called("sto_1").ID != action || it.Paused == nil || it.Step != "code" || !strings.Contains(it.Declined, "the cargo is aboard") {
		t.Fatalf("after the no it is %+v", it)
	}
	w.must(w.book.Reply(action, "1", "she sinks", owner))
	w.settle()
	w.at("sto_1", "cancelled")
	w.endsHold("sto_1")
	w.onlyRan("sto_1", "cancel-review")

	w.create("sto_2", Created{Workflow: "article"})
	w.asks("sto_2", moving(toDo(), "done", "dropped"))
	w.must(w.book.Release(w.called("sto_2").ID, "the key", keeper))
	action = w.called("sto_2").ID
	w.pause("sto_2")
	w.must(w.book.Reply(action, "done", "nobody reads it", owner))
	w.at("sto_2", "dropped")
	if _, moved := w.endsHold("sto_2"); moved.Answered == nil || moved.Answered.ID != action {
		t.Errorf("the move does not name its action: %+v", moved)
	}
}
