package engine

import (
	"context"
	"testing"
	"time"
)

func withoutPlace(t *testing.T, change func(*Step)) *world {
	t.Helper()
	step := Step{Command: "it", NoPlace: true, Needs: []string{"ready"}, Gates: [][]string{{"look"}}, Pass: "last", Stuck: "held"}
	change(&step)
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "it", Pass: "second"}, "second": step, "last": {End: true}, "held": {Park: true}}}
	return newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"},
		Gates: map[string]Gate{"ready": {Command: "it"}, "look": {Command: "it"}}})
}

func (w *world) beginsNext(id string) Action {
	w.t.Helper()
	a := w.first(KindCommand, id)
	w.must(w.book.Do(a, satelle, "host 1"))
	return a
}

func (w *world) atSecond(id string) {
	w.t.Helper()
	w.create(id, Created{Revision: Revision{ID: "one"}})
	w.passed(w.beginsNext(id))
	w.must(w.book.Do(w.first(KindMove, id), satelle, ""))
}

func TestAnItemHoldsNoPlaceAtAStepThatNeedsNone(t *testing.T) {
	t.Parallel()
	w := withoutPlace(t, func(*Step) {})
	is := func(when, place string, want Flow) {
		t.Helper()
		if it := w.item("sto_1"); it.Place != place {
			t.Errorf("%s the place is %q and not %q", when, it.Place, place)
		}
		if applied, state := w.fold(); applied.Flow(state, w.now()) != want {
			t.Errorf("%s the flow is %+v and not %+v", when, applied.Flow(state, w.now()), want)
		}
	}
	w.atSecond("sto_1")
	is("before the first gate", "", Flow{Parked: 1, Waiting: 1})
	ready := w.beginsNext("sto_1")
	is("at the gate before the command", "host 1", Flow{Runs: 1})
	w.pass(time.Hour)
	w.passed(ready)
	is("before the command", "", Flow{})
	w.pass(time.Hour)
	work := w.beginsNext("sto_1")
	if !work.NoPlace {
		t.Fatalf("the command is %+v", work)
	}
	is("at the command", "", Flow{})
	w.pass(time.Minute)
	w.passed(work)
	if it := w.item("sto_1"); it.worked != time.Hour {
		t.Errorf("it was at work for %s, and not for the hour of its gate", it.worked)
	}
	is("before the gate on the command", "", Flow{Parked: 1, Waiting: 1})
	w.beginsNext("sto_1")
	is("at the gate on the command", "host 1", Flow{Runs: 1})
}

func TestWorkWithoutAPlaceEndsAtItsTimeLimit(t *testing.T) {
	t.Parallel()
	const over = "the limit of 2m0s for work without a place ran out"
	for name, stuck := range map[string]string{"with stuck": "held", "without stuck": ""} {
		w := withoutPlace(t, func(s *Step) { s.Stuck, s.Needs, s.Gates = stuck, nil, nil })
		w.atSecond("sto_1")
		cancelled := false
		w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
			w.pass(2 * time.Minute)
			<-ctx.Done()
			cancelled = true
			return Report{Verdict: Failed}
		})
		ctx, stop := context.WithTimeout(t.Context(), time.Minute)
		w.must(w.loop.Settle(ctx))
		stop()
		it := w.item("sto_1")
		if !cancelled || len(it.Open) != 0 {
			t.Errorf("%s: the command is not ended\n%s", name, w.history("sto_1"))
		}
		if stuck != "" && (it.Step != stuck || it.Last.Reason != over) || stuck == "" && (it.Step != "second" || it.Stay != over) {
			t.Errorf("%s: it is at %s, last because %q, and stays because %q", name, it.Step, it.Last.Reason, it.Stay)
		}
	}

	ends := func(w *world, want bool, when string) {
		t.Helper()
		if due := w.due(KindExpire, "sto_1"); len(due) != 0 != want {
			t.Errorf("%s: what ends the command is %+v\n%s", when, due, w.history("sto_1"))
		}
	}
	w := withoutPlace(t, func(s *Step) { s.Limit, s.Needs = Duration(10*time.Minute), nil })
	w.atSecond("sto_1")
	w.beginsNext("sto_1")
	w.pass(9 * time.Minute)
	ends(w, false, "before the limit that is named")
	w.pass(time.Minute)
	ends(w, true, "at the limit that is named")

	w = withoutPlace(t, func(s *Step) { s.Needs = nil })
	w.atSecond("sto_1")
	w.passed(w.beginsNext("sto_1"))
	w.pass(time.Hour)
	if gate := w.first(KindCommand, "sto_1"); gate.Gate != "look" {
		t.Errorf("a gate that waits for a place after the command is ended: %+v", gate)
	}

	w = withoutPlace(t, func(s *Step) { s.Needs = nil })
	w.atSecond("sto_1")
	w.beginsNext("sto_1")
	w.pass(time.Minute)
	from := w.now()
	w.pass(time.Hour)
	w.must(w.book.Away(from, satelle))
	ends(w, false, "after an hour without a prime")
	w.pass(time.Minute)
	ends(w, true, "after two minutes with a prime")
}
