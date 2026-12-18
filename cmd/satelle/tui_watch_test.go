package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

func quiet(t *testing.T, changed <-chan struct{}, d time.Duration, what string) {
	t.Helper()
	select {
	case <-changed:
		t.Fatalf("AC1: %s signalled a change while the ledger was idle", what)
	case <-time.After(d):
	}
}

func signalled(t *testing.T, changed <-chan struct{}, what string) {
	t.Helper()
	at := time.Now()
	select {
	case <-changed:
		t.Logf("AC2: %s signalled in %s", what, time.Since(at).Round(time.Millisecond))
	case <-time.After(2 * time.Second):
		t.Fatalf("AC2: %s did not signal within two seconds", what)
	}
}

func chainEvent(t *testing.T, f *factory.Factory) {
	t.Helper()
	if _, err := f.Observe(factory.OpWouldRefuse, "sess-1", map[string]any{"rule": "no-lease"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestAC1AC2ALocalLedgerIsProbedNotReadWhileIdleAndAChangeSignalsWithinTwoSeconds(t *testing.T) {
	runtime := filepath.Join(t.TempDir(), "runtime")
	f, err := factory.InitOwned(runtime, "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := openReader(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	held, err := reader.current()
	if err != nil {
		t.Fatal(err)
	}
	view := factory.View(reader.Local)
	loads := view.Loads()
	changed, stopped := watchLedger(ctx, reader, 100*time.Millisecond)
	defer func() {
		cancel()
		<-stopped
	}()
	quiet(t, changed, 1500*time.Millisecond, "a local ledger")
	if again, err := reader.current(); err != nil || again != held || view.Loads() != loads {
		t.Fatalf("AC1: an unchanged ledger was read again: %v, %d loads after %d", err, view.Loads(), loads)
	}
	chainEvent(t, f)
	signalled(t, changed, "an event on a local ledger")
	next, err := reader.current()
	if err != nil || next.Sequence != held.Sequence+1 {
		t.Fatalf("AC2: after the event the tui reads %v at %d; want %d", err, next.Sequence, held.Sequence+1)
	}
	if _, err := f.Observe(factory.OpSessionSeen, "sess-2", nil, true); err != nil {
		t.Fatal(err)
	}
	signalled(t, changed, "a session seen on a local ledger")
	if _, err := f.Observe(factory.OpHookRun, "sess-2", map[string]any{"harness": "claude"}, false); err != nil {
		t.Fatal(err)
	}
	quiet(t, changed, time.Second, "a hook run, which the tui does not show,")
}

func TestAC1AC2AJoinedReplicaIsProbedNotReadWhileIdleAndAHubChangeSignalsWithinTwoSeconds(t *testing.T) {
	f, runtime, _ := joinedObserved(t)
	reader, err := openReader(runtime)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader.watching = true
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		reader.Follow(ctx, func(fl replica.Followed) { reader.stale.Store(fl.Err != nil) })
	}()
	defer func() {
		cancel()
		<-followed
	}()
	held, err := reader.current()
	if err != nil {
		t.Fatal(err)
	}
	changed, stopped := watchLedger(ctx, reader, 100*time.Millisecond)
	defer func() {
		cancel()
		<-stopped
	}()
	quiet(t, changed, 1500*time.Millisecond, "a joined replica")
	if again, err := reader.current(); err != nil || again != held {
		t.Fatalf("AC1: an unchanged replica was read again: %v", err)
	}
	chainEvent(t, f)
	signalled(t, changed, "an event at the hub of a joined replica")
	next, err := reader.current()
	if err != nil || next.Sequence <= held.Sequence {
		t.Fatalf("AC2: after the hub's event the tui reads %v at %d; want past %d", err, next.Sequence, held.Sequence)
	}
}
