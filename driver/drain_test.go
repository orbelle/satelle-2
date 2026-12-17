package driver

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// heldPass is a train ledger whose pass blocks in Snapshot until release
// is closed; it counts the passes started.
type heldPass struct {
	TrainLedger
	passes  atomic.Int32
	release chan struct{}
}

func (h *heldPass) Snapshot() (*factory.State, error) {
	h.passes.Add(1)
	<-h.release
	return &factory.State{}, nil // no policy: the pass ends here
}

func drainingDriver(t *testing.T) (*Driver, *heldPass) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	h := &heldPass{release: make(chan struct{})}
	return &Driver{Factory: f, Control: t.TempDir(), Train: &Train{Ledger: h}}, h
}

// AC6: a drain that comes while a train pass runs waits for it: Serve
// keeps going (no new pass is started) until the pass ends, then returns.
func TestDrainWaitsForTheTrainPassInFlight(t *testing.T) {
	d, h := drainingDriver(t)
	ctx := t.Context()
	d.train(ctx)
	for h.passes.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	d.Drain()
	served := make(chan error, 1)
	go func() { served <- d.Serve(ctx, 10*time.Millisecond) }()
	// A fixed window, not a poll: the assertion is that serve does NOT
	// return while the pass runs, which no condition can signal. It spans
	// twenty of serve's 10ms sweeps.
	time.Sleep(200 * time.Millisecond)
	select {
	case err := <-served:
		t.Fatalf("serve returned (%v) while the train pass still ran", err)
	default:
	}
	if d.drained() {
		t.Fatal("drained while the train pass still ran")
	}
	d.train(ctx) // a sweep's deferred pass while draining starts nothing
	close(h.release)
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return once the train pass ended")
	}
	d.Wait()
	if n := h.passes.Load(); n != 1 {
		t.Fatalf("%d train passes ran, want the one in flight only", n)
	}
}

// AC6, AC5: a draining driver, or one whose context has ended (a stop
// handing over), starts no train pass, though a sweep defers one.
func TestNoTrainPassStartsOnceDrainingOrStopped(t *testing.T) {
	d, h := drainingDriver(t)
	close(h.release)
	d.Drain()
	d.train(t.Context())
	d.Wait()
	if n := h.passes.Load(); n != 0 || !d.drained() {
		t.Fatalf("draining: %d passes started, drained %v", n, d.drained())
	}

	d, h = drainingDriver(t)
	close(h.release)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d.train(ctx)
	if err := d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	if n := h.passes.Load(); n != 0 {
		t.Fatalf("stopped: %d passes started", n)
	}
}

// AC6: drained is false while a review runs and true once it ended.
func TestDrainedWaitsForAReview(t *testing.T) {
	d, _ := drainingDriver(t)
	d.Drain()
	d.mu.Lock()
	d.reviewing = map[string]bool{"sto_1": true}
	d.mu.Unlock()
	if d.drained() {
		t.Fatal("drained while a review ran")
	}
	d.mu.Lock()
	delete(d.reviewing, "sto_1")
	d.mu.Unlock()
	if !d.drained() {
		t.Fatal("not drained once the review ended")
	}
}

// AC2: a launcher-held session's recorded stop command runs in its
// recorded directory (Run.Dir), as its alive probe does.
func TestStopHeldRunsTheStopCommandInTheRecordedDir(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "session")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	alive := []string{"sh", "-c", "test -e session"}
	stop := []string{"rm", "session"} // relative: only right in dir
	if got := stopHeld(t.Context(), alive, stop, dir); got != absent {
		t.Fatalf("stopHeld = %v, want absent", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the stop command did not run in %s: %v", dir, err)
	}
}

// AC1 (sto_115d1d2e) with [driver] reload: a session adopted after a serve
// restart is not this process's child, so when a reload hands it over the
// re-executed image polls its process group instead of reaping it (a
// reaper would see no child, take it as exited and stop a live session).
func TestReloadHandsOverARestartAdoptedSessionAsPolled(t *testing.T) {
	d := &Driver{own: map[string]*owned{
		"sto_a": {epoch: 2, agent: "a", principal: "agent:a", session: "sto_a-2", redispatch: 1,
			proc: adoptedProcess(&factory.Run{Group: os.Getpid()})},
	}}
	sessions, _ := d.supervised()
	if len(sessions) != 1 || !sessions[0].Adopted {
		t.Fatalf("handed sessions %+v: want the adopted one marked Adopted", sessions)
	}
	p := adopted(sessions[0])
	if !p.polled() {
		t.Fatal("a handed-over restart-adopted session must be polled, not reaped")
	}
	select {
	case <-p.exited:
		t.Fatal("no reaper may report a session this process never started as exited")
	case <-time.After(50 * time.Millisecond):
	}
	child := adopted(handed{Item: "sto_b", Epoch: 1, Group: -1})
	if child.polled() {
		t.Fatal("a handed-over child session of this process is waited for, not polled")
	}
}
