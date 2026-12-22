package engine

import (
	"context"
	"testing"
)

func TestAnAttemptGoesOnElsewhereAndOnlyTheOneThatIsLostIsGivenOutAgainAC3AC6(t *testing.T) {
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "it", Gates: [][]string{{"left", "right"}}, Pass: "last"}, "last": {End: true}}}
	w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Gates: map[string]Gate{"left": {Command: "it"}, "right": {Command: "it"}}})
	w.create("sto_1", Created{Workflow: "small"})
	due := func() (found []Action) {
		all, err := w.book.Due()
		w.must(err)
		for _, a := range all {
			if a.begins() {
				found = append(found, a)
			}
		}
		return found
	}
	w.loop.Take = func(a Action) (string, []string) {
		if a.Gate != "" {
			return "host 2", nil
		}
		return w.loop.Worker, nil
	}
	stop, cancel := context.WithCancel(t.Context())
	w.loop.Goes = func(a Action) bool { return a.Worker == "host 2" }
	w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
		if a.Worker != "host 2" {
			return Report{Verdict: Passed}
		}
		if a.Event() == 0 {
			t.Error("work that is given out names no event")
		}
		if len(w.book.Begun(w.loop.Goes)) == 2 {
			cancel()
		}
		<-ctx.Done()
		return Report{}
	})
	w.loop.Settle(stop)
	if begun := w.book.Begun(w.loop.Goes); len(begun) != 2 || len(due()) != 0 {
		t.Fatalf("%d attempts go on, and %d are due\n%s", len(begun), len(due()), w.history("sto_1"))
	}
	tries := map[string]int{}
	w.loop.Runners[KindCommand] = fake(func(ctx context.Context, a Action) Report {
		w.mu.Lock()
		defer w.mu.Unlock()
		tries[a.Gate] = max(tries[a.Gate], a.Attempt)
		if a.Gate == "left" && a.Attempt == 1 {
			return Report{Verdict: Cannot, Lost: "the lease ended"}
		}
		revision, err := w.Revision(ctx, a.Item)
		w.must(err)
		return Report{Verdict: Passed, Now: &revision}
	})
	w.settle()
	if it := w.item("sto_1"); !it.Ended || tries["left"] != 2 || tries["right"] != 1 {
		t.Errorf("it is at %s after %v\n%s", it.Step, tries, w.history("sto_1"))
	}
}
