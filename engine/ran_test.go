package engine

import (
	"slices"
	"testing"
	"time"
)

func TestTheEndOfARunIsOfTheOneThatBeganIt(t *testing.T) {
	t.Parallel()
	gated := func(t *testing.T) (w *world, scope, vet Action) {
		w = newWorld(t, startingAt(t, "code", "delivery.toml", "agent = \"coder\"\nskill = \"coder\"\nwrites = [\"**\"]\n", ""))
		w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
		due := w.due(KindCommand, "sto_1")
		if len(due) != 2 {
			t.Fatalf("not both gates are due: %+v", due)
		}
		for _, a := range due {
			w.must(w.book.Do(a, satelle, "host 1"))
		}
		return w, due[0], due[1]
	}
	calling := func(t *testing.T) *world {
		w := newWorld(t, judging(startingAt(t, "code"), 2))
		w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
		a := w.first(KindAgent, "sto_1")
		w.must(w.book.Do(a, satelle, "host 1"))
		r := a.Answer(Passed, "")
		r.Call = toDo()
		w.must(w.book.Finish(r, satelle))
		return w
	}
	for name, c := range map[string]struct {
		do   func(*testing.T) *world
		want []string
	}{
		"work that passed": {func(t *testing.T) *world {
			w := timed(t)
			w.passed(w.begun("sto_1"))
			return w
		}, []string{"coder"}},
		"a gate that asks": {func(t *testing.T) *world {
			w := timed(t)
			w.waitsForAnswer("sto_1")
			return w
		}, []string{"legal"}},
		"a gate that asked and was answered": {func(t *testing.T) *world {
			w := timed(t)
			w.waitsForAnswer("sto_1")
			w.pass(time.Minute)
			w.passed(w.first(KindCheck, "sto_1"))
			return w
		}, []string{"legal"}},
		"work at the limit of its agent": {func(t *testing.T) *world {
			w := timed(t)
			r := w.begun("sto_1").Answer(Cannot, "no more today")
			r.Limit = &Limit{Account: Account{Agent: "coder"}, Until: w.now().Add(time.Hour)}
			w.must(w.book.limited(r, satelle))
			return w
		}, []string{"coder"}},
		"one attempt that lapsed": {func(t *testing.T) *world {
			w, _, vet := gated(t)
			w.must(w.book.lose(vet, "it was killed", satelle))
			return w
		}, []string{"vet"}},
		"a worker that lapsed": {func(t *testing.T) *world {
			w, _, _ := gated(t)
			w.must(w.book.Lapse("sto_1", "host 1", "it was killed", satelle))
			return w
		}, []string{"scope", "vet"}},
		"work that ended with an action": {func(t *testing.T) *world {
			w := calling(t)
			return w
		}, []string{"coder"}},
		"the review of an action": {func(t *testing.T) *world {
			w := calling(t)
			review := w.first(KindCold, "sto_1")
			w.must(w.book.Do(review, satelle, "host 1"))
			w.end(review, Passed)
			return w
		}, []string{"checker"}},
		"the answer of a person": {func(t *testing.T) *world {
			w := newWorld(t, startingAt(t, "approval", "delivery.toml", `gates = ["review", "security", "owner"]`, `gates = ["owner"]`))
			w.create("sto_1", Created{Revision: Revision{ID: "r1"}, Tags: []string{"risk:high"}})
			a := w.first(KindPerson, "sto_1")
			w.must(w.book.Do(a, satelle, "host 1"))
			w.must(w.book.Finish(a.Answer(Passed, "good"), owner))
			return w
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.do(t)
			_, state := w.fold()
			last := uint64(len(w.store.events))
			var who []string
			for _, ran := range state.Ran[last] {
				who = append(who, ran.Who)
				if ran.Worker != "host 1" || ran.Event == last || !slices.Equal(state.Ran[ran.Event], []Working{ran}) {
					t.Errorf("the end names %+v, and its start %+v", ran, state.Ran[ran.Event])
				}
			}
			if !slices.Equal(who, c.want) {
				t.Errorf("the end is of %v, and not of %v:\n%s", who, c.want, w.history("sto_1"))
			}
		})
	}
}
