package host

import (
	"context"
	"path/filepath"
	"slices"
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

func TestAnAgentFindsTheWorkThatAKilledAttemptLeft(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	at := w.revision("sto_1")
	must(t, p.begin(t.Context(), p.start(1), at.ID))
	write(t, filepath.Join(p.dir, "parts/left"), "3\n")
	w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Visit: 1, Source: git(t, w.Root, "rev-parse", "HEAD")})
	r := w.runner(w.perform).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 2, Revision: at, Writes: []string{"parts"}, Source: git(t, w.Root, "rev-parse", "HEAD")})
	if r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if got := w.revision("sto_1").Paths; !slices.Equal(got, []string{"parts/left"}) {
		t.Fatalf("the work that was left is gone: %v", got)
	}
}
