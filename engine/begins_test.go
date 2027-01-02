package engine

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

const unbegun = "it did not begin on its machine within 10m0s"

func (w *world) atGate(g Gate, change ...func(*Step)) *world {
	w.t.Helper()
	w = withoutPlace(w.t, func(s *Step) {
		s.NoPlace = false
		for _, c := range change {
			c(s)
		}
	}, map[string]Gate{"ready": g})
	w.atSecond("sto_1")
	return w
}

func (w *world) atStep(limit Duration, change ...func(*Step)) *world {
	w.t.Helper()
	return w.atGate(Gate{Command: "it"}, append([]func(*Step){func(s *Step) { s.Limit, s.Needs, s.Gates = limit, nil, nil }}, change...)...)
}

type told struct {
	*world
	action Action
	event  uint64
	began  time.Time
	ended  time.Time
}

func (w *world) handsOut(kind Kind, gate string) *told {
	w.t.Helper()
	for _, a := range w.due(kind, "sto_1") {
		if a.Gate == gate {
			w.must(w.book.begin(a, satelle, "host 1", Author{Tells: true}))
			return &told{world: w, action: a, event: w.item("sto_1").Open[key(gate, 0)].seq}
		}
	}
	w.t.Fatalf("%s is not due\n%s", WorkOf(gate), w.history("sto_1"))
	return nil
}

func (r *told) script(now time.Time) Script {
	s := Script{Began: r.began, Ended: r.ended}
	if !r.began.IsZero() {
		if s.Ran = now.Sub(r.began); !r.ended.IsZero() {
			s.Ran = r.ended.Sub(r.began)
		}
	}
	return s
}

func (w *world) hear(all ...*told) {
	heard := map[uint64]Script{}
	for _, r := range all {
		heard[r.event] = r.script(w.now())
	}
	w.book.Hears(heard, Around)
}

func (w *world) staysOn(when string) {
	w.t.Helper()
	if due := append(w.due(KindExpire, "sto_1"), w.due(KindMove, "sto_1")...); len(due) != 0 {
		w.t.Errorf("%s it ends: %+v\n%s", when, due, w.history("sto_1"))
	}
}

func (w *world) expires(when, why string) {
	w.t.Helper()
	if due := w.due(KindExpire, "sto_1"); len(due) != 1 || due[0].Reason != why {
		w.t.Errorf("%s what ends it is %+v, and not %q\n%s", when, due, why, w.history("sto_1"))
	}
}

func (w *world) movesTo(when, to, why string) {
	w.t.Helper()
	if due := w.due(KindMove, "sto_1"); len(due) != 1 || due[0].To != to || due[0].Reason != why {
		w.t.Errorf("%s it moves as %+v, and not to %s because %q\n%s", when, due, to, why, w.history("sto_1"))
	}
}

func TestTheLimitOfAGateCountsFromWhenItsMachineBegins(t *testing.T) {
	t.Parallel()
	const late = 5 * time.Minute
	for name, c := range map[string]struct {
		gate Gate
		kind Kind
		most time.Duration
		why  string
	}{
		"ask without a limit": {Gate{Ask: "it", Answer: "it"}, KindAsk, 2 * time.Minute, "the limit of 2m0s ran out"},
		"ask with a limit":    {Gate{Ask: "it", Answer: "it", Limit: 2 * briefly}, KindAsk, 4 * time.Minute, "the limit of 4m0s ran out"},
		"a command":           {Gate{Command: "it", Limit: 2 * briefly}, KindCommand, 4 * time.Minute, "the limit of 4m0s ran out"},
		"a review":            {Gate{Review: "it", Agents: []string{"reader"}, Limit: 2 * briefly}, KindCold, 4 * time.Minute, "the limit of 4m0s ran out"},
	} {
		w := (&world{t: t}).atGate(c.gate)
		r := w.handsOut(c.kind, "ready")
		w.pass(late)
		w.hear(r)
		w.staysOn(name + " on its way")
		r.began = w.now()
		w.pass(c.most - time.Second)
		w.hear(r)
		w.staysOn(name + " before its limit")
		w.pass(time.Second)
		w.hear(r)
		w.expires(name+" at its limit", c.why)
		if over := w.due(KindExpire, "sto_1")[0].Overrun; (over == nil) != (c.kind == KindAsk) {
			t.Errorf("%s: what it says of the machine is %+v", name, over)
		}
	}

	w := (&world{t: t}).atGate(Gate{Ask: "it", Answer: "it", Limit: 5 * briefly})
	r := w.handsOut(KindAsk, "ready")
	w.pass(late)
	r.began = w.now()
	w.pass(time.Minute)
	r.ended = w.now()
	w.hear(r)
	w.passed(r.action)
	w.pass(9*time.Minute - time.Second)
	w.staysOn("the wait for the answer before the limit")
	w.first(KindCheck, "sto_1")
	w.pass(time.Second)
	w.expires("the wait for the answer at the limit", "the limit of 10m0s ran out")
}

func TestTheLimitOfAStepCountsFromTheFirstWorkThatBegins(t *testing.T) {
	t.Parallel()
	const limit, why = 20 * time.Minute, "the limit of 20m0s at this step ran out"

	w := (&world{t: t}).atStep(Duration(limit))
	r := w.handsOut(KindCommand, "")
	w.pass(9 * time.Minute)
	r.began = w.now()
	w.pass(limit - time.Second)
	w.hear(r)
	w.staysOn("work that came late, before the limit")
	w.pass(time.Second)
	w.hear(r)
	w.movesTo("work that came late, at the limit", "held", why)

	w = (&world{t: t}).atStep(Duration(limit), func(s *Step) { s.Command, s.Gates = "", [][]string{{"ready", "look"}} })
	first := w.handsOut(KindCommand, "ready")
	w.pass(time.Minute)
	second := w.handsOut(KindCommand, "look")
	w.pass(time.Minute)
	second.began = w.now()
	w.pass(3 * time.Minute)
	first.began = w.now()
	w.pass(limit - 3*time.Minute - time.Second)
	w.hear(first, second)
	w.staysOn("two gates, before the limit")
	w.pass(time.Second)
	w.hear(first, second)
	w.movesTo("two gates, at the limit from the one that began first", "held", why)

	w = (&world{t: t}).atStep(Duration(limit), func(s *Step) { s.Gates = [][]string{{"look"}} })
	r = w.handsOut(KindCommand, "")
	w.pass(3 * time.Minute)
	r.began = w.now()
	w.pass(time.Minute)
	r.ended = w.now()
	w.hear(r)
	w.passed(r.action)
	gate := w.handsOut(KindCommand, "look")
	w.pass(5 * time.Minute)
	gate.began = w.now()
	w.pass(limit - 6*time.Minute - time.Second)
	w.hear(gate)
	w.staysOn("a later gate, before the limit")
	w.pass(time.Second)
	w.hear(gate)
	w.movesTo("a later gate, whose way counts", "held", why)

	w = (&world{t: t}).atStep(Duration(limit))
	r = w.handsOut(KindCommand, "")
	w.pass(3 * time.Minute)
	r.began = w.now()
	w.pass(5 * time.Minute)
	from := w.now()
	w.pass(time.Hour)
	w.hear(r)
	w.must(w.book.Away(from, satelle))
	w.pass(limit - 5*time.Minute - time.Second)
	w.hear(r)
	w.staysOn("after an hour without a lead")
	w.pass(time.Second)
	w.hear(r)
	w.movesTo("at the limit without that hour", "held", why)
}

func TestAQuestionPassesWhenItsWorkReachesItsMachineAfterThreeMinutes(t *testing.T) {
	t.Parallel()
	w := (&world{t: t}).atGate(Gate{Ask: "it", Answer: "it"})
	var looks atomic.Int32
	var began atomic.Bool
	w.loop.Tells = func(string) bool { return true }
	w.loop.Hears = func() {
		heard := map[uint64]Script{}
		for _, a := range w.book.Begun(func(a Action) bool { return a.Tells }) {
			var s Script
			if a.Kind != KindAsk || began.Load() {
				s.Began = w.now()
			}
			heard[a.Event()] = s
		}
		w.book.Hears(heard, Around)
		looks.Add(1)
	}
	passes := fake(func(context.Context, Action) Report { return Report{Verdict: Passed} })
	w.loop.Runners[KindCommand], w.loop.Runners[KindCheck] = passes, passes
	w.loop.Runners[KindAsk] = fake(func(ctx context.Context, _ Action) Report {
		w.pass(3 * time.Minute)
		for seen := looks.Load(); looks.Load() < seen+3 && ctx.Err() == nil; {
			time.Sleep(time.Millisecond)
		}
		began.Store(true)
		return Report{Verdict: Passed}
	})
	w.settle()
	if it := w.item("sto_1"); it.Step != "last" {
		t.Errorf("it is at %s: %s\n%s", it.Step, it.Last.Reason, w.history("sto_1"))
	}
}

func TestWorkThatEndedWithinItsLimitCountsWhenItsResultComesLater(t *testing.T) {
	t.Parallel()
	const limit = 20 * time.Minute
	comesLate := func(w *world, gate string) {
		t.Helper()
		r := w.handsOut(KindCommand, gate)
		w.pass(time.Minute)
		r.began = w.now()
		w.pass(limit)
		r.ended = w.now()
		w.hear(r)
		w.pass(limit)
		w.hear(r)
		w.staysOn("before the result is there")
		if w.book.RanOver(r.action) {
			t.Error("work that ended at its limit ran over it")
		}
		w.passed(r.action)
	}

	w := (&world{t: t}).atGate(Gate{Command: "it", Limit: Duration(limit)})
	comesLate(w, "ready")
	if a := w.first(KindCommand, "sto_1"); a.Gate != "" {
		t.Errorf("after the gate %+v is due", a)
	}

	w = (&world{t: t}).atStep(Duration(limit))
	comesLate(w, "")
	w.movesTo("the only work of a step", "last", "the step passed")

	w = (&world{t: t}).atStep(Duration(limit), func(s *Step) { s.Gates = [][]string{{"look"}} })
	comesLate(w, "")
	w.movesTo("a step whose next gate has no time left", "held", "the limit of 20m0s at this step ran out")

	w = (&world{t: t}).atGate(Gate{Command: "it", Limit: Duration(limit)})
	var ran atomic.Int64
	w.loop.Tells = func(string) bool { return true }
	w.loop.Hears = func() {
		heard := map[uint64]Script{}
		for _, a := range w.book.Begun(func(a Action) bool { return a.Tells }) {
			s := Script{Began: w.now().Add(-time.Duration(ran.Load())), Ran: time.Duration(ran.Load())}
			if s.Ran != 0 {
				s.Ended = w.now()
			}
			heard[a.Event()] = s
		}
		w.book.Hears(heard, Around)
	}
	w.loop.Runners[KindCommand] = fake(func(context.Context, Action) Report {
		w.pass(limit + time.Second)
		ran.Store(int64(limit + time.Second))
		return Report{Verdict: Passed}
	})
	w.settle()
	if it := w.item("sto_1"); it.Step != "held" || it.Last.Reason != "ready cannot: the limit of 20m0s ran out" {
		t.Errorf("after work that ran over its limit it is at %s: %s\n%s", it.Step, it.Last.Reason, w.history("sto_1"))
	}
}

func TestWorkThatDoesNotBeginEndsAfterTenMinutesAndSaysSo(t *testing.T) {
	t.Parallel()
	const long = Duration(time.Hour)
	for name, c := range map[string]struct {
		world *world
		gate  string
		why   string
	}{
		"a gate with a limit":           {(&world{t: t}).atGate(Gate{Command: "it", Limit: long}), "ready", "ready cannot: " + unbegun},
		"the work of a step":            {(&world{t: t}).atStep(long), "", unbegun},
		"a gate of a step with a limit": {(&world{t: t}).atGate(Gate{Command: "it"}, func(s *Step) { s.Limit = long }), "ready", "ready cannot: " + unbegun},
	} {
		w := c.world
		r := w.handsOut(KindCommand, c.gate)
		w.pass(Around)
		w.hear()
		w.staysOn(name + ", of whose machine nothing is heard,")
		w.pass(-time.Second)
		w.hear(r)
		w.staysOn(name + " before the ten minutes")
		w.pass(time.Second)
		w.expires(name, unbegun)
		end := w.first(KindExpire, "sto_1")
		if end.Overrun != nil {
			t.Errorf("%s: a machine that did not begin it is said to have run out of a limit: %+v", name, end.Overrun)
		}
		w.must(w.book.Do(end, satelle, ""))
		w.movesTo(name, "held", c.why)
	}

	w := (&world{t: t}).atGate(Gate{Command: "it"})
	r := w.handsOut(KindCommand, "ready")
	w.pass(time.Hour)
	w.hear(r)
	w.staysOn("work without a limit")
}

func TestTheNextLeadGivesWorkItsWholeLimitWhateverItsClockSays(t *testing.T) {
	t.Parallel()
	const limit = 20 * time.Minute
	for _, ahead := range []time.Duration{3 * time.Hour, -3 * time.Hour} {
		for gate, w := range map[string]*world{
			"ready": (&world{t: t}).atGate(Gate{Command: "it", Limit: Duration(limit)}),
			"":      (&world{t: t}).atStep(Duration(limit)),
		} {
			r := w.handsOut(KindCommand, gate)
			w.pass(5 * time.Minute)
			began := w.now()
			w.pass(10 * time.Minute)
			next, err := Open(w.store, "host-2", func() time.Time { return w.now().Add(ahead) })
			w.must(err)
			first := w.book
			w.book = next
			name := WorkOf(gate) + " with a clock that is off by " + ahead.String()
			w.staysOn(name + ", of which nothing is heard,")
			hears := func() {
				ran := w.now().Sub(began)
				next.Hears(map[uint64]Script{r.event: {Began: w.now().Add(ahead - ran), Ran: ran}}, Around)
			}
			hears()
			w.staysOn(name)
			w.pass(limit - 10*time.Minute - time.Second)
			hears()
			w.staysOn(name + " before its limit")
			w.pass(time.Second)
			hears()
			if gate != "" {
				w.expires(name, "the limit of 20m0s ran out")
			} else {
				w.movesTo(name, "held", "the limit of 20m0s at this step ran out")
			}
			w.book = first
		}
	}

	for _, ahead := range []time.Duration{0, 5 * time.Minute, -5 * time.Minute, 3 * time.Hour, -3 * time.Hour} {
		for _, first := range []bool{true, false} {
			for _, unled := range []time.Duration{0, 30 * time.Second} {
				name := fmt.Sprintf("a later gate given out by the lead before: %v, after %s without a lead, with a clock that is off by %s", first, unled, ahead)
				w := (&world{t: t}).atStep(Duration(limit), func(s *Step) { s.Gates = [][]string{{"look"}} })
				r := w.handsOut(KindCommand, "")
				r.began = w.now()
				w.pass(time.Minute)
				r.ended = w.now()
				w.hear(r)
				w.passed(r.action)
				var gate *told
				if first {
					gate = w.handsOut(KindCommand, "look")
					gate.began = w.now()
					w.pass(time.Minute)
				}
				now := func() time.Time { return w.now().Add(ahead) }
				next, err := Open(w.store, "host-2", now)
				w.must(err)
				w.book = next
				hears := func() {
					heard := map[uint64]Script{}
					if gate != nil {
						s := gate.script(w.now())
						s.Began = s.Began.Add(ahead)
						heard[gate.event] = s
					}
					next.Hears(heard, Around)
				}
				from := now()
				w.pass(unled)
				hears()
				if unled != 0 {
					w.must(next.Away(from, satelle))
				}
				w.staysOn(name + ", at once,")
				left := limit - time.Minute
				if gate == nil {
					gate = w.handsOut(KindCommand, "look")
					gate.began = w.now()
				} else {
					left -= time.Minute
				}
				w.pass(time.Minute)
				hears()
				a := next.Begun(func(Action) bool { return true })[0]
				s := gate.script(w.now())
				s.Began = s.Began.Add(ahead)
				if got, want := next.RunsUntil(a, s), now().Add(left-time.Minute); !got.Equal(want) {
					t.Errorf("%s: it runs until %s and not %s", name, got, want)
				}
				w.pass(left - time.Minute - time.Second)
				hears()
				w.staysOn(name + " before the limit of the step")
				w.pass(time.Second)
				hears()
				w.movesTo(name, "held", "the limit of 20m0s at this step ran out")
			}
		}
	}
}

func TestTheTimeOfAStepWithoutWorkThatRunsGoesOnUnderTheNextLeadWhateverItsClockSays(t *testing.T) {
	t.Parallel()
	const limit = 20 * time.Minute
	for _, ahead := range []time.Duration{0, 3 * time.Hour, -3 * time.Hour} {
		for _, held := range []bool{false, true} {
			name := fmt.Sprintf("on hold: %v, with a clock that is off by %s", held, ahead)
			w := (&world{t: t}).atStep(Duration(limit), func(s *Step) { s.Gates = [][]string{{"look"}} })
			r := w.handsOut(KindCommand, "")
			r.began = w.now()
			w.pass(5 * time.Minute)
			r.ended = w.now()
			w.hear(r)
			w.passed(r.action)
			if held {
				w.must(w.book.Pause("sto_1", "", time.Time{}, "it waits", keeper))
				w.pass(time.Hour)
			}
			next, err := Open(w.store, "host-2", func() time.Time { return w.now().Add(ahead) })
			w.must(err)
			w.book = next
			if held {
				_, err := next.Tag([]string{"sto_1"}, []string{"green"}, nil, "it is green", keeper)
				w.must(err)
				w.pass(time.Hour)
				w.must(next.Unpause("sto_1", "it goes on", keeper))
			}
			w.staysOn(name + ", at once,")
			w.pass(15*time.Minute - time.Second)
			w.staysOn(name + " before the limit")
			w.pass(time.Second)
			w.movesTo(name, "held", "the limit of 20m0s at this step ran out")
		}
	}
}

func TestThePlaceOfWorkIsTakenUntilItsLimitFromWhenItBegan(t *testing.T) {
	t.Parallel()
	const limit = 20 * time.Minute
	for gate, w := range map[string]*world{
		"ready": (&world{t: t}).atGate(Gate{Command: "it", Limit: Duration(limit)}),
		"":      (&world{t: t}).atStep(Duration(limit)),
	} {
		r := w.handsOut(KindCommand, gate)
		given := w.now()
		a := w.book.Begun(func(Action) bool { return true })[0]
		until := func(when string, want time.Time) {
			t.Helper()
			if got := w.book.RunsUntil(a, r.script(w.now())); !got.Equal(want) {
				t.Errorf("%s %s runs until %s and not %s", WorkOf(gate), when, got, want)
			}
		}
		until("before it begins", given.Add(Around+limit))
		w.pass(5 * time.Minute)
		r.began = w.now()
		w.pass(time.Minute)
		until("once it has begun", r.began.Add(limit))
		from := w.now()
		w.pass(time.Hour)
		w.hear(r)
		w.must(w.book.Away(from, satelle))
		until("after an hour without a lead", r.began.Add(time.Hour+limit))
	}
}
