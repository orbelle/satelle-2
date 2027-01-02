package engine

import (
	"slices"
	"testing"
	"time"
)

func sessionNamed(id string) Actor {
	by := orchestrator
	by.Session = id
	return by
}

func (w *world) remains(by Actor) (items []string) {
	w.t.Helper()
	all, err := w.book.Remains(by, Presence{There: true})
	w.must(err)
	for _, r := range all {
		if len(r.Keys) == 0 || r.Says == "" {
			w.t.Errorf("what remains is not told: %+v", r)
		}
		items = append(items, r.Item)
	}
	return items
}

func TestOnlyWhatTheSessionItselfCanMoveRemainsForIt(t *testing.T) {
	t.Parallel()
	first, second := sessionNamed("s-1"), sessionNamed("s-2")
	takes := func(step string) func(*world) {
		return func(w *world) {
			w.poem("sto_1", "")
			w.must(w.book.Move("sto_1", step, "", "on", first))
		}
	}
	awaits := func(step string, until time.Duration) func(*world) {
		return func(w *world) {
			w.poem("sto_1", "")
			w.poem("sto_2", step)
			if until != 0 {
				w.holdOn("sto_2", "", w.now().Add(until))
			}
			w.must(w.book.Pause("sto_1", "sto_2", time.Time{}, "first the other", first))
		}
	}
	for name, c := range map[string]struct {
		does func(*world)
		want []string
	}{
		"a person":                                {takes("away"), nil},
		"a gate of a person":                      {takes("judge"), nil},
		"a place":                                 {takes("write"), nil},
		"work under way":                          {func(w *world) { takes("write")(w); w.does(KindAgent, "sto_1") }, nil},
		"an item that waits for a time":           {awaits("", time.Hour), nil},
		"an item that waits for a person":         {awaits("away", 0), nil},
		"an item that ended":                      {takes("sung"), nil},
		"an item that it left":                    {func(w *world) { takes("desk")(w); w.must(w.book.Leave("sto_1", first)) }, nil},
		"the orchestrator":                        {takes("desk"), []string{"sto_1"}},
		"nobody":                                  {takes("rest"), []string{"sto_1"}},
		"an item that waits for the orchestrator": {awaits("desk", 0), []string{"sto_1"}},
		"a time": {func(w *world) {
			w.poem("sto_1", "")
			w.must(w.book.Pause("sto_1", "", w.now().Add(time.Hour), "later", first))
		}, nil},
		"two that wait for each other": {func(w *world) {
			awaits("", 0)(w)
			w.holdOn("sto_2", "sto_1", time.Time{})
		}, []string{"sto_1"}},
		"what it only raised and asked about": {func(w *world) {
			w.poem("sto_1", "desk")
			w.must(w.book.Create("sto_2", Created{Title: "a line"}, first))
			_, err := w.book.Tell("sto_1", "is it seen", first)
			w.must(err)
			w.goes("sto_2", "stage")
			_, err = w.book.Ask("sto_2", *toDo(), first)
			w.must(err)
			w.tellsMachines(Recipient{All: true}, time.Hour, "look at it", first)
		}, nil},
		"what another took": {func(w *world) {
			w.poem("sto_1", "")
			w.poem("sto_2", "")
			w.must(w.book.Move("sto_1", "desk", "", "on", second))
			w.must(w.book.Pause("sto_2", "sto_1", time.Time{}, "first the other", first))
		}, nil},
		"the factory that it leads": {func(w *world) {
			w.poem("sto_1", "desk")
			w.poem("sto_2", "desk")
			w.poem("sto_3", "")
			w.poem("sto_4", "rest")
			w.must(w.book.Move("sto_1", "write", "", "on", first))
			w.must(w.book.Move("sto_3", "desk", "", "on", second))
		}, []string{"sto_2"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, poems(t, nil))
			c.does(w)
			if got := w.remains(first); !slices.Equal(got, c.want) {
				t.Errorf("%v remain, and not %v", got, c.want)
			}
		})
	}
}

func TestTwoSessionsOfOneNameCanBothBeginOnAnItemAndEachLeavesItForItself(t *testing.T) {
	t.Parallel()
	first, second := sessionNamed("s-1"), sessionNamed("s-2")
	w := newSteered(t)
	w.stopped("sto_1")
	w.must(w.book.BeginOn("sto_1", first))
	began := w.book.f.state.Orchestrating[0]
	w.pass(time.Minute)
	w.must(w.book.BeginOn("sto_1", second))
	if now := w.book.f.state.Orchestrating; len(now) != 1 || now[0] != began {
		t.Errorf("how long others are kept from it became %+v", now)
	}
	took := func(want ...string) {
		t.Helper()
		if got := w.item("sto_1").Took; !slices.Equal(got, want) {
			t.Errorf("%v took it, and not %v", got, want)
		}
	}
	took("s-1", "s-2")
	w.must(w.book.Leave("sto_1", second))
	took("s-1")
	w.must(w.book.Move("sto_1", "backlog", "", "again", first))
	w.must(w.book.Leave("sto_1", first))
	took()
	w.refused(w.book.Leave("sto_1", first), "has not begun on sto_1")
}
