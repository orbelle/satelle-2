package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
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

func TestAC1AC2JoinedServeSettlesTheReloadedBuildsHealthWindowAndRecordsItAsItsPrincipal(t *testing.T) {
	t.Setenv("SATELLE_TOKEN_FILE", "")
	x := newFollowedHub(t)
	store, _ := x.joined(t)
	bin := filepath.Join(t.TempDir(), "satelle")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 2.2.150\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := driver.NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	control := t.TempDir()
	a := driver.Attempt{State: driver.AttemptPending, From: strings.Repeat("1", 64), To: r.Running(), Path: bin, Prev: bin + driver.PrevSuffix,
		Host: "joined-host", Deadline: time.Now().Add(6 * time.Second).Format(time.RFC3339Nano)}
	raw, _ := json.Marshal(a)
	if err := os.MkdirAll(filepath.Dir(driver.UpgradeFile(control)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driver.UpgradeFile(control), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	log := &syncedLog{}
	var pings atomic.Int32
	exited := atomic.Int32{}
	exited.Store(-1)
	d := &driver.Driver{Factory: store, Control: control, Log: log, Reload: r, Hub: store.Reach, Actor: store.Principal,
		Notify: func(string) error { pings.Add(1); return nil }, Exit: func(code int) { exited.Store(int32(code)) }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := d.Begin(ctx)
	defer s.End()
	done := make(chan error, 1)
	go func() { done <- followHub(ctx, store, joinedSweeps{Driver: d, sweeps: s}, control, false, log) }()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end) && exited.Load() == -1; time.Sleep(50 * time.Millisecond) {
		if got, _ := driver.ReadAttempt(control); got == nil {
			break
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ctx = t.Context()
	if got, err := driver.ReadAttempt(control); err != nil || got != nil || exited.Load() != -1 || pings.Load() == 0 {
		t.Fatalf("AC1: the joined serve's health window did not settle: attempt %+v %v, exit %d, %d ping(s)\n%s", got, err, exited.Load(), pings.Load(), log)
	}
	if err := store.Sync(ctx, false); err != nil {
		t.Fatal(err)
	}
	snap, _ := x.f.Snapshot()
	by := ""
	for _, e := range snap.Events {
		if e.Operation == factory.OpDriverUpgraded {
			by = e.Actor
		}
	}
	if by != store.Principal || !strings.Contains(log.String(), "recorded driver.upgraded") {
		t.Fatalf("AC2: driver.upgraded recorded at the hub by %q, want %q\n%s", by, store.Principal, log)
	}
}
