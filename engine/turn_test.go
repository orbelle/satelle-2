package engine

import (
	"reflect"
	"testing"
	"time"
)

func (w *world) steady() (turn time.Time) {
	w.t.Helper()
	applied, state := w.fold()
	now := w.now()
	due, turn := Decide(applied, state, now), NextTurn(applied, state, now)
	span := turn.Sub(now)
	if turn.IsZero() {
		span = 90 * day
	}
	for i := range 17 {
		at := now.Add(span*time.Duration(i)/16 - time.Duration(i/16))
		if got := Decide(applied, state, at); !reflect.DeepEqual(got, due) {
			w.t.Errorf("before the turn at %s, %s after the start, what is due changes from\n%+v\nto\n%+v", turn, at.Sub(now), due, got)
			break
		}
	}
	return turn
}

func TestWhatIsDueStaysTheSameUntilTheNextTurnAndNoLonger(t *testing.T) {
	t.Parallel()
	w := withoutPlace(t, func(s *Step) { s.Needs, s.Gates = nil, nil })
	w.atSecond("sto_1")
	if turn := w.steady(); !turn.IsZero() {
		t.Errorf("before the work begins a time changes it: %s", turn)
	}
	w.beginsNext("sto_1")
	if turn := w.steady(); !turn.IsZero() {
		t.Errorf("a time changes work without a place that has begun: %s", turn)
	}

	gate := func(g Gate) *world {
		w := withoutPlace(t, func(s *Step) { s.NoPlace, s.Gates = false, nil }, map[string]Gate{"ready": g})
		w.atSecond("sto_1")
		w.beginsNext("sto_1")
		return w
	}
	if turn := gate(Gate{Command: "it", NoPlace: true}).steady(); !turn.IsZero() {
		t.Errorf("a time changes a gate without a place that has begun: %s", turn)
	}
	w = gate(Gate{Command: "it", Limit: briefly})
	began := w.now()
	w.pass(30 * time.Second)
	if turn := w.steady(); !turn.Equal(began.Add(time.Duration(briefly))) {
		t.Fatalf("a gate that began at %s turns at %s", began, turn)
	}
	w.pass(began.Add(time.Duration(briefly)).Sub(w.now()))
	if due := w.due(KindExpire, "sto_1"); len(due) != 1 {
		t.Errorf("at the turn the gate does not end: %+v", due)
	}
}
