package engine

import "testing"

func TestAC4TheBookSaysWhatAnActMade(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	by := satelle
	by.Act = "run_one"
	says := func(act, subject string, sequence uint64, done bool) {
		t.Helper()
		got, at, ok, err := w.book.Made(act)
		w.must(err)
		if got != subject || at != sequence || ok != done {
			t.Errorf("AC4: %s made %q in event %d: %v", act, got, at, ok)
		}
	}
	says("run_one", "", 0, false)
	w.must(w.book.Create("sto_1", Created{Title: "one"}, by))
	made := uint64(len(w.store.events))
	if err := w.book.Create("sto_2", Created{Title: "one"}, by); err != ErrDone {
		t.Errorf("AC4: the same act again: %v", err)
	}
	by.Act = "run_two"
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, by))
	for range 2 {
		says("run_one", "sto_1", made, true)
		says("run_two", "sto_1", made+1, true)
		says("", "", 0, false)
		w.must(w.book.Restart())
	}
}

func TestAC1WhoIsTheAgentOrElseTheGateOrTheCommand(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a    Action
		want string
	}{
		{Action{Kind: KindAgent, Agent: "coder"}, "coder"},
		{Action{Kind: KindCold, Gate: "plan-review", Agent: "reviewer"}, "reviewer"},
		{Action{Kind: KindCommand, Gate: "unit", Command: "test"}, "unit"},
		{Action{Kind: KindCommand, Command: "pr"}, "pr"},
	} {
		if got := (Attempt{Action: c.a}).Who(); got != c.want {
			t.Errorf("AC1: %+v is the work of %q, and not %q", c.a, got, c.want)
		}
	}
}
