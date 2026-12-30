package engine

import (
	"cmp"
	"context"
	"maps"
	"testing"
	"time"
)

func withoutPlace(t *testing.T, change func(*Step), more ...map[string]Gate) *world {
	t.Helper()
	step := Step{Command: "it", NoPlace: true, Needs: []string{"ready"}, Gates: [][]string{{"look"}}, Pass: "last", Stuck: "held"}
	change(&step)
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "it", Pass: "second"}, "second": step, "last": {End: true}, "held": {Park: true}}}
	gates := map[string]Gate{"ready": {Command: "it"}, "look": {Command: "it"}}
	for _, m := range more {
		maps.Copy(gates, m)
	}
	return newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"}, Gates: gates})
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

func TestAnItemThatRunsOnlyLightWorkHoldsNoPlaceWhileAnotherGateIsDue(t *testing.T) {
	t.Parallel()
	is := func(w *world, when, place string, want Flow) {
		t.Helper()
		if it := w.item("sto_1"); it.Place != place {
			t.Errorf("%s the place is %q and not %q", when, it.Place, place)
		}
		if applied, state := w.fold(); applied.Flow(state, w.now()) != want {
			t.Errorf("%s the flow is %+v and not %+v", when, applied.Flow(state, w.now()), want)
		}
	}
	w := withoutPlace(t, func(s *Step) { s.NoPlace, s.Needs, s.Gates = false, nil, [][]string{{"light", "look"}} },
		map[string]Gate{"light": {Command: "it", NoPlace: true}})
	w.atSecond("sto_1")
	w.passed(w.beginsNextOf("sto_1", "", "host 1"))
	is(w, "before the gates", "host 1", Flow{Parked: 1})
	w.beginsNextOf("sto_1", "light", "host 1")
	is(w, "at the light gate alone", "", Flow{Parked: 1, Waiting: 1})
	look := w.beginsNextOf("sto_1", "look", "host 2")
	is(w, "at both gates", "host 2", Flow{Runs: 1})
	w.must(w.book.Lapse("sto_1", "host 1", "it stopped", satelle))
	light := w.beginsNextOf("sto_1", "light", "host 3")
	is(w, "when the light gate begins after the other", "host 2", Flow{Runs: 1})
	w.passed(look)
	is(w, "when only the light gate still runs", "", Flow{})
	w.passed(light)

	w = withoutPlace(t, func(s *Step) { s.Command, s.Agent, s.Needs = "", "coder", nil })
	w.atSecond("sto_1")
	w.must(w.book.Do(w.first(KindAgent, "sto_1"), satelle, "host 1"))
	is(w, "at the work of an agent", "", Flow{})
}

func (w *world) beginsNextOf(id, gate, worker string) Action {
	w.t.Helper()
	for _, a := range w.due(KindCommand, id) {
		if a.Gate == gate {
			w.must(w.book.Do(a, satelle, worker))
			return a
		}
	}
	w.t.Fatalf("%s is not due for %s\n%s", WorkOf(gate), id, w.history(id))
	return Action{}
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

	const hour = Duration(time.Hour)
	for _, c := range []struct {
		name string
		step func(*Step)
		gate Gate
		kind Kind
		at   Duration
		why  string
	}{
		{"the command of a gate", nil, Gate{Command: "it", NoPlace: true}, KindCommand, briefly, "the limit of 2m0s ran out"},
		{"the command of a gate with a limit", nil, Gate{Command: "it", NoPlace: true, Limit: 5 * briefly}, KindCommand, 5 * briefly, "the limit of 10m0s ran out"},
		{"the script ask", nil, Gate{Ask: "it", Answer: "it"}, KindAsk, briefly, "the limit of 2m0s ran out"},
		{"the script ask with a limit", nil, Gate{Ask: "it", Answer: "it", Limit: 5 * briefly}, KindAsk, 5 * briefly, "the limit of 10m0s ran out"},
		{"a review", nil, Gate{Review: "it", Agents: []string{"reader"}, NoPlace: true, Limit: hour}, KindCold, hour, "the limit of 1h0m0s ran out"},
		{"the agent of a step", func(s *Step) { s.Command, s.Agent, s.Needs, s.Limit = "", "coder", nil, hour }, Gate{Command: "it"}, KindAgent, 0, ""},
	} {
		w := withoutPlace(t, func(s *Step) {
			if s.NoPlace = c.step != nil; s.NoPlace {
				c.step(s)
			}
		}, map[string]Gate{"ready": c.gate})
		w.atSecond("sto_1")
		w.must(w.book.Do(w.first(c.kind, "sto_1"), satelle, "host 1"))
		w.pass(time.Duration(cmp.Or(c.at, hour)) - time.Second)
		ends(w, false, c.name+" before its limit")
		w.pass(time.Second)
		if c.at == 0 {
			if it := w.first(KindMove, "sto_1"); it.To != "held" {
				t.Errorf("%s at its limit: %+v", c.name, it)
			}
			continue
		}
		if due := w.due(KindExpire, "sto_1"); len(due) != 1 || due[0].Reason != c.why {
			t.Errorf("%s at its limit: %+v", c.name, due)
		}
	}
}

func TestTheTimeOfTheScriptAskEndsWithItAndNotWithTheWaitForTheAnswer(t *testing.T) {
	t.Parallel()
	asks := func() *world {
		w := withoutPlace(t, func(s *Step) { s.NoPlace = false }, map[string]Gate{"ready": {Ask: "it", Answer: "it"}})
		w.atSecond("sto_1")
		return w
	}
	w := asks()
	cancelled := false
	w.loop.Runners[KindAsk] = fake(func(ctx context.Context, _ Action) Report {
		w.pass(2 * time.Minute)
		<-ctx.Done()
		cancelled = true
		return Report{Verdict: Failed}
	})
	w.settle()
	if it := w.item("sto_1"); !cancelled || it.Step != "held" || it.Last.Reason != "ready cannot: the limit of 2m0s ran out" {
		t.Errorf("a script that does not end: it is at %s because %q\n%s", it.Step, it.Last.Reason, w.history("sto_1"))
	}

	w = asks()
	is := func(when string, want Flow) {
		t.Helper()
		if it := w.item("sto_1"); it.Place != "" {
			t.Errorf("%s it has the place %q", when, it.Place)
		}
		if applied, state := w.fold(); applied.Flow(state, w.now()) != want {
			t.Errorf("%s the flow is %+v and not %+v", when, applied.Flow(state, w.now()), want)
		}
	}
	ask := w.first(KindAsk, "sto_1")
	w.must(w.book.Do(ask, satelle, "host 1"))
	is("while it asks", Flow{})
	w.passed(ask)
	w.pass(365 * 24 * time.Hour)
	is("while it waits for the answer", Flow{Waiting: 1})
	w.first(KindCheck, "sto_1")
	if due := w.due(KindExpire, "sto_1"); len(due) != 0 {
		t.Errorf("the wait for the answer has an end: %+v", due)
	}
}
