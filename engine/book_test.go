package engine

import (
	"slices"
	"testing"
	"time"
)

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

func TestWhoeverAsksWhileTheLedgerIsReplacedIsAnsweredFromTheNewOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	theirs := &memory{events: slices.Clone(w.store.events)}
	other, err := Open(theirs, "host-2", w.now)
	w.must(err)
	w.must(w.book.Create("sto_mine", Created{Title: "mine"}, satelle))
	w.must(other.Create("sto_theirs", Created{Title: "theirs"}, satelle))
	if len(w.store.events) != len(theirs.events) {
		t.Fatalf("the ledgers hold %d and %d events", len(w.store.events), len(theirs.events))
	}
	var mine, taken bool
	var recorded error
	answered := make(chan struct{})
	w.must(w.book.Replace(func() error {
		w.store.mu.Lock()
		w.store.events = slices.Clone(theirs.events)
		w.store.mu.Unlock()
		go func() {
			defer close(answered)
			w.book.View(func(_ Applied, state State) {
				mine, taken = state.Items["sto_mine"] != nil, state.Items["sto_theirs"] != nil
			})
			recorded = w.book.Create("sto_next", Created{Title: "next"}, satelle)
		}()
		select {
		case <-answered:
		case <-time.After(200 * time.Millisecond):
		}
		return nil
	}))
	<-answered
	if mine || !taken {
		t.Errorf("the story that was taken away is there: %v, and the one that came: %v", mine, taken)
	}
	w.must(recorded)
	if _, err := Open(w.store, "host-1", w.now); err != nil {
		t.Errorf("the ledger cannot be read after a record that was made meanwhile: %v", err)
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
