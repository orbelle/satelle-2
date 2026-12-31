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

func (w *world) overstays(a Action, s Script) string {
	return w.book.Overstays(a, s, Around)
}

func TestWorkWithoutAPlaceEndsWhenItsScriptDoesNotStartOrItsResultDoesNotCome(t *testing.T) {
	t.Parallel()
	const unstarted, unreported = "its script did not start within 10m0s", "its script ended, and its result did not come within 10m0s"
	for name, stuck := range map[string]string{"with stuck": "held", "without stuck": ""} {
		for _, gate := range []string{"", "look"} {
			for _, over := range []string{unstarted, unreported} {
				name := name + ", " + WorkOf(gate) + ", " + over
				w := withoutPlace(t, func(s *Step) {
					if s.Stuck, s.Needs = stuck, nil; gate == "" {
						s.Gates = nil
					}
				}, map[string]Gate{"look": {Command: "it", NoPlace: true}})
				w.atSecond("sto_1")
				if gate != "" {
					w.passed(w.beginsNext("sto_1"))
				}
				began, cancelled := w.now(), false
				w.loop.Overstays = func(a Action) string {
					if over == unreported {
						return w.overstays(a, Script{began, began.Add(time.Minute)})
					}
					return w.overstays(a, Script{})
				}
				w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
					w.pass(Around + time.Minute)
					<-ctx.Done()
					cancelled = true
					return Report{Verdict: Failed}
				})
				ctx, stop := context.WithTimeout(t.Context(), time.Minute)
				w.must(w.loop.Settle(ctx))
				stop()
				it, why := w.item("sto_1"), over
				if gate != "" {
					why = gate + " cannot: " + over
				}
				if !cancelled || len(it.Open) != 0 {
					t.Errorf("%s: the command is not ended\n%s", name, w.history("sto_1"))
				}
				if stuck != "" && (it.Step != stuck || it.Last.Reason != why) || stuck == "" && (it.Step != "second" || it.Stay != why) {
					t.Errorf("%s: it is at %s, last because %q, and stays because %q", name, it.Step, it.Last.Reason, it.Stay)
				}
			}
		}
	}

	light := func(gate string, limit Duration) (*world, Action) {
		w := withoutPlace(t, func(s *Step) {
			if s.Needs, s.Gates = nil, nil; gate == "" {
				s.Limit = limit
			} else {
				s.Gates = [][]string{{gate}}
			}
		}, map[string]Gate{"look": {Command: "it", NoPlace: true, Limit: limit}})
		w.atSecond("sto_1")
		if gate != "" {
			w.passed(w.beginsNext("sto_1"))
		}
		w.beginsNext("sto_1")
		return w, w.book.Begun(func(Action) bool { return true })[0]
	}
	for _, c := range []struct {
		gate  string
		limit Duration
		over  string
	}{
		{"", 0, "the limit of 2m0s for work without a place ran out"},
		{"", Duration(3 * time.Minute), "the limit of 3m0s for work without a place ran out"},
		{"look", 0, "the limit of 2m0s ran out"},
		{"look", Duration(3 * time.Minute), "the limit of 3m0s ran out"},
	} {
		w, a := light(c.gate, c.limit)
		name := WorkOf(c.gate) + " with the limit " + c.limit.String()
		goesOn := func(when string, s Script) {
			t.Helper()
			if why := w.overstays(a, s); why != "" || w.item("sto_1").Step != "second" || len(w.due(KindMove, "sto_1"))+len(w.due(KindExpire, "sto_1")) != 0 {
				t.Errorf("%s ends %s: %q\n%s", name, when, why, w.history("sto_1"))
			}
		}
		w.pass(9 * time.Minute)
		goesOn("before its script", Script{})
		s := Script{Began: w.now()}
		w.pass(time.Minute)
		s.Ended = w.now()
		w.pass(9 * time.Minute)
		goesOn("after its script", s)
		w.passed(a)
		if move := w.first(KindMove, "sto_1"); move.To != "last" {
			t.Errorf("%s: after a script of a minute it goes to %s: %s", name, move.To, move.Reason)
		}

		w, a = light(c.gate, c.limit)
		s, most := Script{Began: w.now()}, Around+time.Duration(cmp.Or(c.limit, briefly))
		w.pass(most - time.Second)
		if why := w.overstays(a, s); why != "" {
			t.Errorf("%s: a script that runs is ended early: %q", name, why)
		}
		w.pass(time.Second)
		if why := w.overstays(a, s); why != c.over {
			t.Errorf("%s: a script that nothing stopped at its limit ends with %q", name, why)
		}
	}

	w := withoutPlace(t, func(s *Step) { s.Needs = nil })
	w.atSecond("sto_1")
	w.passed(w.beginsNext("sto_1"))
	w.pass(time.Hour)
	if gate := w.first(KindCommand, "sto_1"); gate.Gate != "look" {
		t.Errorf("a gate that waits for a place after the command is ended: %+v", gate)
	}

	for over, s := range map[string]func(time.Time) Script{unstarted: func(time.Time) Script { return Script{} }, unreported: func(now time.Time) Script { return Script{now, now} }} {
		w, a := light("", 0)
		s := s(w.now())
		w.pass(time.Minute)
		from := w.now()
		w.pass(time.Hour)
		w.must(w.book.Away(from, satelle))
		w.pass(8 * time.Minute)
		if why := w.overstays(a, s); why != "" {
			t.Errorf("an hour without a prime counts: %q", why)
		}
		w.pass(2 * time.Minute)
		if why := w.overstays(a, s); why != over {
			t.Errorf("after ten minutes with a prime it ends with %q and not %q", why, over)
		}
	}

	ends := func(w *world, want bool, when string) {
		t.Helper()
		if due := w.due(KindExpire, "sto_1"); len(due) != 0 != want {
			t.Errorf("%s: what ends the command is %+v\n%s", when, due, w.history("sto_1"))
		}
	}
	const hour = Duration(time.Hour)
	for _, c := range []struct {
		name string
		step func(*Step)
		gate Gate
		kind Kind
		at   Duration
		why  string
	}{
		{"the script ask", nil, Gate{Ask: "it", Answer: "it"}, KindAsk, briefly, "the limit of 2m0s ran out"},
		{"the script ask with a limit", nil, Gate{Ask: "it", Answer: "it", Limit: 5 * briefly}, KindAsk, 5 * briefly, "the limit of 10m0s ran out"},
		{"the command of a gate that takes a place", nil, Gate{Command: "it", Limit: 5 * briefly}, KindCommand, 5 * briefly, "the limit of 10m0s ran out"},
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
