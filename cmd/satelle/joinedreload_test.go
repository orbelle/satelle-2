package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

type reexecutingSweeps struct {
	countedSweeps
	due      int
	betweens int
}

func (r *reexecutingSweeps) Between() bool {
	r.betweens++
	return r.betweens > r.due
}

func TestAC1JoinedServeReexecutesBetweenSweepsOnceAReloadIsDue(t *testing.T) {
	x := newFollowedHub(t)
	store, _ := x.joined(t)
	sw := &reexecutingSweeps{countedSweeps: countedSweeps{sweeps: make(chan time.Time, 16)}, due: 1}
	sw.next.Store(time.Now().Add(50 * time.Millisecond).UnixMilli())
	log := &syncedLog{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- followHub(ctx, store, sw, "/control", false, log) }()
	sw.swept(t, "at start")
	sw.swept(t, "at the deadline")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("AC1: the joined serve kept following the hub after a re-execution was due\n%s", log)
	}
	if sw.betweens != 2 || strings.Contains(log.String(), "sweep:") {
		t.Fatalf("AC1: %d look(s) between sweeps, want 2\n%s", sw.betweens, log)
	}
}
