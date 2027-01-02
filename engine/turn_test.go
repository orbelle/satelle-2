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
	turn = NextTurn(applied, state, now)
	span := turn.Sub(now)
	if turn.IsZero() {
		span = 90 * day
	}
	says := func(at time.Time) map[string]any {
		due := Decide(applied, state, at)
		var open, lacks, runs []string
		for _, x := range state.Exceptions {
			if x.Open(at) {
				open = append(open, x.ID)
			}
			if x.LacksWords(at) {
				lacks = append(lacks, x.ID)
			}
		}
		rows := Schedules(applied, state, at, []string{"host 1"}, nil)
		for _, row := range rows {
			if row.Due(at) {
				runs = append(runs, row.Name)
			}
		}
		return map[string]any{"is due": due, "comes next": WhatNext(applied, state, at), "is on hold": Holding(applied, state, at), "the views show": Views(applied, state, due, at, nil),
			"goes on": ProgressOf(applied, state, at), "no trial gets on with": StuckTrials(applied, state, at), "is excepted": [][]string{open, lacks}, "is planned": rows, "is to run": runs}
	}
	was := says(now)
	for i := range 17 {
		at := now.Add(span*time.Duration(i)/16 - time.Duration(i/16))
		for what, got := range says(at) {
			if !reflect.DeepEqual(got, was[what]) {
				w.t.Fatalf("before the turn at %s, %s after the start, what %s changes from\n%+v\nto\n%+v", turn, at.Sub(now), what, was[what], got)
			}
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

	turns := func(what string, w *world, at time.Time) {
		t.Helper()
		if turn := w.steady(); !turn.Equal(at) {
			t.Errorf("%s turns at %s, and not at %s", what, turn, at)
		}
	}
	w = withoutPlace(t, func(s *Step) { s.Needs, s.Gates, s.IssueAfter = nil, nil, Duration(time.Hour) })
	w.atSecond("sto_1")
	turns("a story that is quiet", w, w.now().Add(time.Hour))

	w = newWorld(t, &Set{Workflows: map[string]Workflow{"sweep": {Name: "sweep", Start: "first", Steps: map[string]Step{"first": {Command: "it", Pass: "last"}, "last": {End: true}}}},
		Rules: Rules{Default: "sweep"}, Schedules: map[string]Schedule{"dust": {Workflow: "sweep", Every: Duration(time.Hour), On: OnFactory, Repository: "child"}}})
	since := w.now()
	w.pass(10 * time.Minute)
	turns("a schedule", w, since.Add(time.Hour))
	w.pass(time.Hour)
	w.must(w.book.run("tsk_1", "dust", "", "", Presence{}, func(Schedule, *Timetable) error { return nil }, satelle))
	started := w.now()
	w.pass(time.Minute)
	turns("a schedule whose run goes on", w, started.Add(time.Hour))

	w = rostered(t, true)
	w.excepted("x")
	turns("an exception that is open", w, w.exception("exc_x").Until)
}
