package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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
// starts no backoff, writes no unreachable mark, and the next sweep goes
// ahead.
func TestABusyHubStartsNoOutageBackoff(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	busy := busyHub()
	if hub.Unreachable(busy) || !hub.Busy(busy) {
		t.Fatalf("a busy hub's error reads unreachable=%v busy=%v", hub.Unreachable(busy), hub.Busy(busy))
	}
	d := &Driver{Control: control, Log: &bytes.Buffer{}, Hub: func() error { return busy }}
	if d.noteHub(busy) {
		t.Fatal("a busy hub was noted as an outage")
	}
	if ok, err := d.reachable(context.Background()); !ok || err != nil {
		t.Fatalf("a busy hub is unreachable to the sweep: %v %v", ok, err)
	}
	if d.offline() {
		t.Fatal("a busy hub put the driver offline")
	}
	if _, down := UnreachableSince(d.runtime()); down {
		t.Fatal("a busy hub wrote the unreachable mark")
	}
}

// Review of d590ab1f, finding 7: an upgrade's health window counts a sweep
// whose hub is busy as one that reached it, so a busy hub never rolls a good
// build back.
func TestABusyHubCountsTowardsTheHealthWindow(t *testing.T) {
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
	if n := h.count(); n != HealthSweeps-1 {
		t.Fatalf("%d sweeps against a busy hub counted, want %d", n, HealthSweeps-1)
	}
	if !h.due(clock.now()).Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("a busy hub moved the deadline to %s, as an outage would", h.due(clock.now()))
	}
}
