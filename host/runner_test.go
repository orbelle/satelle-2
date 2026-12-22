package host

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestTheAgentsWorkOfAnItemRunsAloneAndItsGatesTogether(t *testing.T) {
	w := newTrial(t)
	most := func(kinds ...engine.Kind) int64 {
		var now, top atomic.Int64
		run := w.runner(func(context.Context, engine.Action) (engine.Report, error) {
			top.Store(max(top.Load(), now.Add(1)))
			time.Sleep(200 * time.Millisecond)
			now.Add(-1)
			return engine.Report{Verdict: engine.Passed}, nil
		})
		done := make(chan struct{})
		for _, kind := range kinds {
			go func() {
				run.Run(context.Background(), engine.Action{Item: "sto_1", Kind: kind, Revision: engine.Revision{ID: "r"}})
				done <- struct{}{}
			}()
		}
		for range kinds {
			<-done
		}
		return top.Load()
	}
	if n := most(engine.KindAgent, engine.KindCommand, engine.KindAgent); n != 1 {
		t.Errorf("%d worked in one worktree at once, with an agent among them", n)
	}
	if n := most(engine.KindCommand, engine.KindCold); n != 2 {
		t.Errorf("%d gates ran at once and not 2", n)
	}
}

func TestAnItemWithNoRevisionYetIsGivenTheOneItIsAt(t *testing.T) {
	w := newTrial(t)
	w.apply()
	w.story("sto_1", "child")
	got := ""
	run := w.runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
		got = a.Revision.ID
		return engine.Report{Verdict: engine.Passed}, nil
	})
	run.Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent})
	if want := w.revision("sto_1").ID; got != want {
		t.Fatalf("it is told revision %q and not %q", got, want)
	}
}
