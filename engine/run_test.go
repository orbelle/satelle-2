package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
)

func TestResultsThatComeTogetherAreAllRecordedBeforeTheNextChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const together = 5
		flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "it", Pass: "last"}, "last": {End: true}}}
		w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}})
		for i := range together + 1 {
			w.create(fmt.Sprintf("sto_%d", i+1), Created{Workflow: "small"})
		}
		ends := make(chan struct{})
		w.loop.Runners[KindCommand] = fake(func(context.Context, Action) Report {
			<-ends
			return Report{Verdict: Passed}
		})
		finished := func() (n int) {
			for i := range together + 1 {
				n += strings.Count(w.history(fmt.Sprintf("sto_%d", i+1)), OpFinished)
			}
			return n
		}
		given, waited := map[string]bool{}, false
		w.loop.Take = func(a Action) (string, []string) {
			switch {
			case len(given) < together:
				given[a.Item] = true
				return w.loop.Worker, nil
			case !waited:
				waited = true
				close(ends)
				synctest.Wait()
				return "", nil
			}
			if n := finished(); n < together {
				t.Errorf("%d of %d results are recorded when the next piece of work is given out", n, together)
			}
			return w.loop.Worker, nil
		}
		w.must(w.loop.Settle(t.Context()))
		if n := finished(); !waited || n != together+1 {
			t.Errorf("%d pieces of work are finished, and not %d", n, together+1)
		}
	})
}
