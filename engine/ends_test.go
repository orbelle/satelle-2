package engine

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestALoopThatEndsStartsNothingNewAndRecordsWhatRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	var ends atomic.Bool
	w.loop.Ends = ends.Load
	w.loop.Author = func(a Action) (Author, error) {
		if a.Item == "sto_2" {
			return Author{}, Waits("it is at its limit")
		}
		return Author{Session: newSession(w), Family: "first", Agent: a.Agent}, nil
	}
	hold := make(chan struct{})
	w.hold["plan sto_1"] = hold
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.loop.Run(ctx) }()
	did := func(id string) (all []string) {
		events, _ := w.store.Read(0)
		for _, e := range events {
			if e.Subject == id {
				all = append(all, e.Operation+" "+e.Station)
			}
		}
		return all
	}
	until := func(id, what string) {
		t.Helper()
		for !slices.Contains(did(id), what) {
			if ctx.Err() != nil {
				t.Fatalf("%s never came to %s: %v", id, what, did(id))
			}
			time.Sleep(time.Millisecond)
		}
	}
	until("sto_1", OpStarted+" plan")
	until("sto_2", OpWaited+" plan")
	ends.Store(true)
	w.create("sto_3", Created{})
	time.Sleep(20 * w.loop.Every)
	select {
	case err := <-done:
		t.Fatalf("the loop ends with %v while an agent works", err)
	default:
	}
	close(hold)
	if err := <-done; err != nil {
		t.Fatalf("the loop ends with %v", err)
	}
	first := did("sto_1")
	if at := slices.Index(first, OpStarted+" plan"); !slices.Contains(first[at+1:], OpFinished+" plan") ||
		slices.Contains(first[at+1:], OpStarted+" plan") || slices.Contains(first, OpLapsed+" plan") {
		t.Errorf("the work that ran is recorded as %v", first)
	}
	if second := did("sto_2"); slices.Contains(second, OpResumed+" plan") {
		t.Errorf("an item that waits for an agent is resumed: %v", second)
	}
	if third := did("sto_3"); slices.Contains(third, OpStarted+" backlog") {
		t.Errorf("something new is started: %v", third)
	}
	ends.Store(false)
	w.loop.Author = nil
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.until(id, "done")
	}
}

func TestALoopThatLeavesRecordsNothingForWhatGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.loop.Author = func(a Action) (Author, error) {
		return Author{Session: newSession(w), Family: "first", Agent: a.Agent}, nil
	}
	hold := make(chan struct{})
	w.hold["plan sto_1"] = hold
	w.create("sto_1", Created{})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	did := func(what string) (n int) {
		events, _ := w.store.Read(0)
		for _, e := range events {
			if e.Subject == "sto_1" && e.Operation+" "+e.Station == what {
				n++
			}
		}
		return n
	}
	var ends, yes atomic.Bool
	var asked atomic.Int64
	w.loop.Ends = ends.Load
	w.loop.Leave = func(runs []Action) bool {
		if len(runs) != 1 || runs[0].Item != "sto_1" || runs[0].Step != "plan" {
			t.Errorf("the loop asks to leave %+v", runs)
		}
		asked.Add(1)
		return yes.Load()
	}
	free := make(chan struct{})
	work := w.loop.Runners[KindAgent]
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		select {
		case <-free:
			return work.Run(ctx, a)
		case <-ctx.Done():
			return Report{Verdict: Cannot, Reason: "it was stopped"}
		}
	})
	done := make(chan error, 1)
	go func() { done <- w.loop.Run(ctx) }()
	for did(OpStarted+" plan") == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	ends.Store(true)
	for asked.Load() < 3 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("the loop ended with %v after a no", err)
	default:
	}
	yes.Store(true)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if did(OpFinished+" plan") != 0 || did(OpLapsed+" plan") != 0 {
		t.Fatal("the loop recorded something for what goes on")
	}
	ends.Store(false)
	close(free)
	close(hold)
	w.loop.Goes = func(a Action) bool { return a.Step == "plan" }
	w.until("sto_1", "done")
	if did(OpStarted+" plan") != did(OpFinished+" plan") || did(OpLapsed+" plan") != 0 {
		t.Errorf("the attempt was started %d times, finished %d times and lapsed %d times", did(OpStarted+" plan"), did(OpFinished+" plan"), did(OpLapsed+" plan"))
	}
}

func TestWhatRunsIsNotOverBeforeItsResultIsRecorded(t *testing.T) {
	t.Parallel()
	w := timed(t)
	w.create("sto_1", Created{})
	var looked atomic.Pointer[context.Context]
	w.loop.Runners[KindCheck] = fake(func(ctx context.Context, _ Action) Report {
		looked.Store(&ctx)
		return Report{Verdict: Passed, Reason: "they agree"}
	})
	w.loop.Revisions = late{w.loop.Revisions, func() {
		if ctx := looked.Load(); ctx != nil && (*ctx).Err() != nil && !strings.Contains(w.history("sto_1"), "they agree") {
			t.Error("the look is over, and its result is not recorded")
		}
	}}
	w.settle()
	if !strings.Contains(w.history("sto_1"), "they agree") {
		t.Errorf("the look has no result\n%s", w.history("sto_1"))
	}
}
