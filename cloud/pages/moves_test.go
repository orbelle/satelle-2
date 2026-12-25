package pages_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func moving(c engine.Call, moves ...string) engine.Call {
	for i := 0; i < len(moves); i += 2 {
		c.Moves = append(c.Moves, engine.CallMove{Answer: moves[i], To: moves[i+1]})
	}
	return c
}

func judgedToInk(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		essay := set.Workflows["essay"]
		for i, r := range essay.Routes {
			if r.To == engine.Prior {
				essay.Routes[i].Gates = [][]string{{"worthy"}}
			}
		}
		set.Workflows["essay"] = essay
	})
	return w
}

func (w *world) asksInLimbo(id string, c engine.Call) uint64 {
	w.t.Helper()
	w.create(id, engine.Created{Title: "Title of " + id})
	w.toLimbo(id)
	n, err := w.book.Ask(id, c, keeper)
	w.must(err)
	return n
}

func TestAnOpenedActionSaysBeforeThePressWhichAnswerMovesTheStoryAndWhereTo(t *testing.T) {
	t.Parallel()
	w := judgedToInk(t)
	n := w.asksInLimbo("sto_1", moving(errand, "done", "binned", "cannot", "inking"))
	w.asksInLimbo("sto_2", moving(choosing, "1", "binned", "3", "inking"))
	const (
		binned = "It moves %s from limbo to binned."
		inked  = "It moves %s from limbo to inking once these gates pass: worthy."
		stays  = "It moves nothing: %s stays at limbo."
	)
	says := func(id, text string) string { return fmt.Sprintf(text, id) }

	detail := w.detail("sto_1")
	w.has("the opened do", words(detail), "Done "+says("sto_1", binned), "Cannot do it "+says("sto_1", inked), "Send back "+says("sto_1", stays))
	detail = w.detail("sto_2")
	w.has("the opened decision", words(detail), "Black It is dear. "+says("sto_2", binned), "Blue recommended It fades. "+says("sto_2", stays), "Red It shouts. "+says("sto_2", inked))
	w.equal("the buttons of the decision", buttonsOf(detail), "Black", "Blue", "Red", "None of these", "Send back")

	detail = w.detail("sto_1", "bo")
	w.has("what bo reads", words(detail), "Done "+says("sto_1", binned)+" You cannot give this answer: the route from limbo to binned is for patron, and bo is not one.")
	w.equal("the buttons for bo", buttonsOf(detail), "Cannot do it", "Send back")
	w.equal("the buttons of the decision for bo", buttonsOf(w.detail("sto_2", "bo")), "Blue", "Red", "None of these", "Send back")

	if sent := w.post(w.reply("sto_1", "Done")); sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
		t.Fatalf("one press is answered with %d, and sent %+v", sent.Code, w.source.acts)
	}
	if a := w.source.acts[0]; a.What != cloud.ActReply || a.For != n || a.Answer != engine.ReplyDone || a.To != "" {
		t.Errorf("it sent %+v", a)
	}
	w.must(w.book.Reply(n, engine.ReplyDone, "", patron))
	w.has("the history", words(w.page(listed+"/sto_1")), fmt.Sprintf("answered action %d, %s: done, which moved it to binned", n, errand.Title))
}

func TestAnActionWhoseMoveWasDeclinedIsOfferedAgainWithTheReason(t *testing.T) {
	t.Parallel()
	w := judgedToInk(t)
	n := w.asksInLimbo("sto_1", moving(errand, "done", "inking"))
	w.must(w.book.Reply(n, engine.ReplyDone, "", patron))
	if row, open := rowsOf(w.page(needs))["s-sto_1"]; open {
		t.Errorf("while its gate judges it is still asked: %s", words(row))
	}
	w.finish(w.start("sto_1"), engine.Failed, "it is still dry", machine)
	w.must(w.book.Do(w.next("sto_1"), machine, ""))
	detail := w.detail("sto_1")
	w.has("the action after its move was declined", words(detail), errand.Title, "The last move was declined:", "it is still dry", fmt.Sprintf("as action %d", n))
	w.equal("its buttons", buttonsOf(detail), "Done", "Cannot do it", "Send back")
}

func TestEachAnswerAtAParkedStepSaysThatItMovesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i, c := range []struct {
		call    engine.Call
		answers []string
	}{
		{errand, []string{"Done", "Cannot do it", "Send back"}},
		{choosing, []string{"Choose", "None of these", "Send back"}},
		{permit, []string{"Allow once", "Always allow This one run may do it, and it asks for a rule of the factory, which comes into force only once it is reviewed.", "Refuse " + permit.Refused, "Send back"}},
	} {
		parked, works := fmt.Sprintf("sto_%d", 2*i+1), fmt.Sprintf("sto_%d", 2*i+2)
		w.asksInLimbo(parked, c.call)
		var want []string
		for _, answer := range c.answers {
			want = append(want, answer+" It moves nothing: "+parked+" stays at limbo.")
		}
		w.has("at a parked step", words(w.detail(parked)), want...)
		w.asks(works, c.call)
		if got := words(w.detail(works)); strings.Contains(got, "It moves") || !strings.Contains(got, "The step begins again") {
			t.Errorf("at another step it says %s", got)
		}
	}
}
