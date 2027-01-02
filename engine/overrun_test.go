package engine

import (
	"reflect"
	"testing"
	"time"
)

func TestALimitNamesTheMachinesThatWereAtWorkWhenItRanOut(t *testing.T) {
	t.Parallel()
	const hour = Duration(time.Hour)
	works := func(name string) func(*Step) {
		return func(s *Step) { s.Command, s.NoPlace, s.Needs, s.Gates = "", false, nil, [][]string{{name}} }
	}
	ran := func(at ...string) *Overrun { return &Overrun{hour, at} }
	for name, c := range map[string]struct {
		step  func(*Step)
		gates map[string]Gate
		runs  func(w *world)
		kind  Kind
		op    string
		want  *Overrun
	}{
		"a gate at work": {works("look"), map[string]Gate{"look": {Command: "it", Limit: hour}}, func(w *world) {
			w.beginsNextOf("sto_1", "look", "host 2")
		}, KindExpire, OpFinished, ran("host 2")},
		"a step with gates on two machines": {func(s *Step) {
			works("")(s)
			s.Gates, s.Limit = [][]string{{"look", "ready"}}, hour
		}, nil, func(w *world) {
			w.beginsNextOf("sto_1", "ready", "host 3")
			w.beginsNextOf("sto_1", "look", "host 2")
		}, KindMove, OpMoved, ran("host 2", "host 3")},
		"a step that goes nowhere": {func(s *Step) { s.NoPlace, s.Needs, s.Stuck, s.Limit = false, nil, "", hour }, nil, func(w *world) {
			w.beginsNext("sto_1")
		}, KindStay, OpStayed, ran("host 1")},
		"a step with one gate over and none at work": {func(s *Step) {
			works("")(s)
			s.Gates, s.Limit = [][]string{{"look", "ready"}}, hour
		}, nil, func(w *world) {
			w.passed(w.beginsNextOf("sto_1", "ready", "host 3"))
		}, KindMove, OpMoved, nil},
		"a gate of a person": {works("look"), map[string]Gate{"look": {Person: "ann", Limit: hour}}, func(w *world) {
			w.must(w.book.Do(w.first(KindPerson, "sto_1"), satelle, ""))
		}, KindExpire, OpFinished, nil},
		"a gate that was asked": {works("look"), map[string]Gate{"look": {Ask: "it", Answer: "it", Limit: hour}}, func(w *world) {
			a := w.first(KindAsk, "sto_1")
			w.must(w.book.Do(a, satelle, "host 1"))
			w.passed(a)
		}, KindExpire, OpFinished, nil},
		"a gate without a place": {works("look"), map[string]Gate{"look": {Review: "it", Agents: []string{"reader"}, NoPlace: true, Limit: hour}}, func(w *world) {
			w.must(w.book.Do(w.first(KindCold, "sto_1"), satelle, "host 1"))
		}, KindExpire, OpFinished, nil},
		"a step without a place": {func(s *Step) { s.Command, s.Agent, s.Needs, s.Limit = "", "coder", nil, hour }, nil, func(w *world) {
			w.must(w.book.Do(w.first(KindAgent, "sto_1"), satelle, "host 1"))
		}, KindMove, OpMoved, nil},
	} {
		w := withoutPlace(t, c.step, c.gates)
		w.atSecond("sto_1")
		c.runs(w)
		w.pass(time.Hour)
		due := w.first(c.kind, "sto_1")
		if !reflect.DeepEqual(due.Overrun, c.want) {
			t.Errorf("%s: at its limit it names %+v, and not %+v", name, due.Overrun, c.want)
		}
		w.must(w.book.Do(due, satelle, ""))
		events, err := w.store.Read(0)
		w.must(err)
		last := events[len(events)-1]
		w.must(with(last, func(r struct{ Overrun *Overrun }) {
			if last.Operation != c.op || !reflect.DeepEqual(r.Overrun, c.want) {
				t.Errorf("%s: the ledger has %s with %+v, and not %s with %+v", name, last.Operation, r.Overrun, c.op, c.want)
			}
		}))
	}

	w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"30m\"")
	w.reports["plan"] = []Report{atLimit(w, 5*time.Hour)}
	w.after(0, "plan")
	w.after(31*time.Minute, "blocked")
	if moves := w.moves("sto_1"); moves[len(moves)-1].Overrun != nil {
		t.Errorf("a step that waited for its agent names %+v", moves[len(moves)-1].Overrun)
	}
}
