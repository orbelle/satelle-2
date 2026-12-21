package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	remote "github.com/orbelle/satelle/v2/pool"
)

// busyHub is what the replica returns once a command the hub shed has used
// its retries: 503 with Retry-After, answered by the hub itself.
func busyHub() error {
	return &hub.RetryAfterError{After: 2 * time.Second, Err: fmt.Errorf("%w: %w", hub.ErrBusy,
		remote.RemoteError{StatusCode: 503, Message: "the hub is busy: the line for the factory's lock is longer than the request's deadline"})}
}

// Review of d590ab1f, finding 7: a busy hub is not an outage: noting it
// starts no backoff and writes no unreachable mark, and the next sweep's
// probe goes ahead. Residual B: noting it ends the sweep (noteHub is true,
// as for an outage) until the Retry-After it named has passed.
func TestABusyHubStartsNoOutageBackoffAndEndsTheSweepUntilItsRetryAfter(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	busy := busyHub()
	if hub.Unreachable(busy) || !hub.Busy(busy) {
		t.Fatalf("a busy hub's error reads unreachable=%v busy=%v", hub.Unreachable(busy), hub.Busy(busy))
	}
	clock := &fakeClock{at: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	d := &Driver{Control: control, Log: &bytes.Buffer{}, Clock: clock.now, Hub: func() error { return busy }}
	if !d.noteHub(busy) {
		t.Fatal("B: a busy hub did not end the pass that met it")
	}
	if d.offline() {
		t.Fatal("a busy hub put the driver offline")
	}
	if _, down := UnreachableSince(d.runtime()); down {
		t.Fatal("a busy hub wrote the unreachable mark")
	}
	if ok, err := d.reachable(context.Background()); !ok || err != nil {
		t.Fatalf("a busy hub is unreachable to the sweep: %v %v", ok, err)
	}
	if !d.busy() || !d.halted(context.Background()) {
		t.Fatal("B: the sweep goes on against a hub that asked it to wait")
	}
	if at, ok := d.busyAt(); !ok || time.Until(at) <= time.Second || time.Until(at) > 2*time.Second {
		t.Fatalf("B: the driver waits until %v, want the hub's 2s Retry-After", at)
	}
	clock.pass(2 * time.Second)
	if d.busy() {
		t.Fatal("B: the driver still waits after the Retry-After passed")
	}
}

// Residual B: the sweep's passes stop at the first busy answer, so a sweep
// against a shedding hub sends one command, not one per pass.
func TestTheSweepsPassesStopAtTheFirstBusyAnswer(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{at: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	d := &Driver{Control: control, Log: &bytes.Buffer{}, Clock: clock.now, Hub: func() error { return nil }}
	d.passesOnce.Do(func() {})
	sent := 0
	pass := func(context.Context, sweepStep) {
		sent++
		d.noteHub(busyHub())
	}
	d.passes = []func(context.Context, sweepStep){pass, pass, pass}
	d.runSweepPasses(context.Background(), sweepStep{})
	if sent != 1 {
		t.Fatalf("B: a sweep against a busy hub ran %d passes, want 1", sent)
	}
}

// Residual B: while a busy hub's Retry-After runs, the driver's next sweep
// is at its end, or at the driver lease's renewal when that is due first:
// the renewal is never held behind a busy hub's queue.
func TestTheNextSweepWaitsTheRetryAfterButNotPastTheLeaseRenewal(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &Driver{Control: control, Log: &bytes.Buffer{}, Tick: time.Hour, Hub: func() error { return nil }}
	shed := &hub.RetryAfterError{After: 20 * time.Second, Err: fmt.Errorf("%w: shed", hub.ErrBusy)}
	d.noteHub(shed)
	if next := time.Until(d.Next()); next <= 15*time.Second || next > 20*time.Second {
		t.Fatalf("B: the next sweep is in %s, want the hub's 20s Retry-After", next)
	}
	d.mu.Lock()
	d.lease = &factory.DriverLease{Epoch: 1}
	d.renewed = time.Now().Add(-time.Hour + 5*time.Second) // due in 5s
	d.mu.Unlock()
	if next := time.Until(d.Next()); next > 6*time.Second {
		t.Fatalf("B: the next sweep is in %s, past the driver lease's renewal in 5s", next)
	}
}

// Review of d590ab1f, finding 7, and of 4568a8a2: a busy hub never rolls a
// good build back, but a sweep the hub shed proves nothing either: it does
// not count, does not move the deadline as an outage would, and extends the
// window past its deadline instead of failing it.
func TestABusyHubNeitherProvesNorFailsTheHealthWindow(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	clock := &fakeClock{at: t0}
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, _, _ := leasedStory(t)
	h := &health{deadline: t0.Add(2 * time.Minute)}
	d := &Driver{Factory: f, Control: control, Log: &bytes.Buffer{}, Clock: clock.now, Hub: func() error { return busyHub() },
		Notify: func(string) error { return nil }, health: h}
	for range HealthSweeps - 1 {
		d.afterSweep(busyHub())
		clock.pass(10 * time.Second)
	}
	if n := h.count(); n != 0 {
		t.Fatalf("%d sweeps the hub shed counted as proof, want 0", n)
	}
	if !h.due(clock.now()).Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("a busy hub moved the deadline to %s, as an outage would", h.due(clock.now()))
	}
	if v, why := h.judge(t0.Add(3 * time.Minute)); v != windowExtended || !strings.Contains(why, "the hub did not answer 2 sweeps") {
		t.Fatalf("past the deadline after busy sweeps: verdict %v (%s), want extended", v, why)
	}
}
