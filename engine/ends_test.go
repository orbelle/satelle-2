package engine

import (
	"context"
	"slices"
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
