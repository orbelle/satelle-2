package engine

import (
	"errors"
	"reflect"
	"testing"
)

func TestABookOfWhatWasPulledAnswersAsTheOneItCameFromAndTakesNoChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{Category: "small", Tags: []string{"after:sto_none"}, Repository: "child"})
	}
	w.must(w.book.Move("sto_2", "cancelled", "", "not now", owner))
	events, err := w.store.Read(0)
	w.must(err)
	applied, state := w.fold()
	p := Pulled{Head: events[len(events)-1], Applied: applied, Removed: state.Removed}
	for _, l := range state.Limits {
		p.Limits = append(p.Limits, l)
	}
	for _, id := range state.Order {
		p.Items = append(p.Items, *state.Items[id])
	}
	b := p.Book(w.now)
	was, wasHash := w.book.Head()
	if at, hash := b.Head(); at != was || hash != wasHash {
		t.Errorf("it stands at %d %s, and the other at %d %s", at, hash, was, wasHash)
	}
	for _, id := range append(state.Order, "sto_none") {
		want, there, err := w.book.Item(id)
		w.must(err)
		got, found, err := b.Item(id)
		w.must(err)
		if want.place, got.place = 0, 0; found != there || !reflect.DeepEqual(got, want) {
			t.Errorf("%s is %+v, %v and not %+v, %v", id, got, found, want, there)
		}
	}
	if err := b.Move("sto_1", "cancelled", "", "not now", owner); !errors.Is(err, errPulled) {
		t.Errorf("a change ends with %v", err)
	}
	if it, _, _ := b.Item("sto_1"); it.Ended {
		t.Errorf("after the change that was refused the story is %+v", it)
	}
}

func TestAGivenStateHasItsOpenWorkAndRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, lookedAt(t)))
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, Created{Category: "small", Repository: "child"})
	}
	w.must(w.book.Move("sto_2", "cancelled", "", "not now", owner))
	events, err := w.store.Read(0)
	w.must(err)
	applied, state := w.fold()
	p := Pulled{Head: events[len(events)-1], Applied: applied}
	given := p.Over(w.store, "one", w.now)
	due, err := given.Due()
	w.must(err)
	if len(due) != 0 {
		t.Errorf("before its items are given it has %+v to do", due)
	}
	for _, id := range state.Order {
		p.Items = append(p.Items, *state.Items[id])
	}
	given.Takes(p)
	want, err := w.book.Due()
	w.must(err)
	if due, err = given.Due(); err != nil || len(due) == 0 || !reflect.DeepEqual(due, want) {
		t.Errorf("it has %+v to do, %v, and with the whole ledger %+v", due, err, want)
	}
	if err := given.Move("sto_1", "cancelled", "", "not now", owner); !errors.Is(err, errPulled) {
		t.Errorf("a change ends with %v", err)
	}
	if after, err := w.store.Read(0); err != nil || len(after) != len(events) {
		t.Errorf("the ledger has %d events and had %d, %v", len(after), len(events), err)
	}
}
