package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// windowClock is a health window's clock the test moves.
type windowClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *windowClock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *windowClock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// windowDriver is a re-executed build in its health window: its attempt is
// pending to its own digest, started at t0 with a 2-minute window.
func windowDriver(t *testing.T, t0 time.Time) (*Driver, *windowClock, *atomic.Int32, *syncLog, string) {
	t.Helper()
	f, _, _ := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-new")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := Attempt{State: AttemptPending, From: strings.Repeat("1", 64), To: r.Running(), Path: bin, Prev: bin + ".prev", Host: "nuc",
		Started: t0.Format(time.RFC3339Nano), Deadline: t0.Add(2 * time.Minute).Format(time.RFC3339Nano), Health: "2m0s"}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	clk := &windowClock{t: t0}
	var code atomic.Int32
	log := &syncLog{}
	d := &Driver{Factory: f, Control: control, Log: log, Reload: r, Build: Build{Version: "2.0.0-new", Commit: revB},
		Clock: clk.now, HealthTick: time.Millisecond, Exit: func(c int) { code.Store(int32(c)) },
		Notify: func(string) error { return nil }}
	d.settleAttempt()
	if d.window() == nil {
		t.Fatalf("no health window\n%s", log.String())
	}
	return d, clk, &code, log, control
}

// guardOnce runs the window's guard for a few of its ticks at the clock's
// time and reports the exit status it asked for (0: none).
func guardOnce(d *Driver, code *atomic.Int32) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	d.guardHealth(ctx)
	return int(code.Load())
}

func upgradedRecorded(t *testing.T, d *Driver) bool {
	t.Helper()
	s, err := d.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverUpgraded {
			return true
		}
	}
	return false
}

// A slow sweep (one sweep longer than the whole window) is not a failure:
// the window is extended while it runs, and the build is proven once its
// sweeps complete.
func TestASlowSweepLongerThanTheWindowPasses(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	d, clk, code, log, control := windowDriver(t, t0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	clk.set(at(30))
	d.afterSweep(nil)
	clk.set(at(90))
	d.afterSweep(nil)
	clk.set(at(100))
	d.sweepBegan() // the third sweep runs for five minutes, past the deadline
	clk.set(at(130))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("a slow sweep failed the window (exit %d)\n%s", c, log.String())
	}
	a, err := ReadAttempt(control)
	if err != nil || a == nil || a.State != AttemptPending {
		t.Fatalf("attempt %+v %v", a, err)
	}
	if !strings.Contains(a.Unproven, "sweeps are slow: 2 of 3") || !strings.Contains(a.Unproven, "a sweep running since 2026-12-21T00:17:40Z") ||
		a.Ceiling != "2026-12-21T00:46:00Z" || a.Extended != "2026-12-21T00:18:10Z" {
		t.Fatalf("the attempt does not say why it is unproven, with the times: %+v", a)
	}
	if line := a.UnprovenLine(); !strings.Contains(line, "unproven: sweeps are slow") || !strings.Contains(line, "up to 2026-12-21T00:46:00Z") {
		t.Fatalf("status line %q", line)
	}
	clk.set(at(400))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("exit %d while the sweep runs\n%s", c, log.String())
	}
	d.afterSweep(nil) // the slow sweep completes, reaching the hub
	if !upgradedRecorded(t, d) || d.window() != nil {
		t.Fatalf("three sweeps that reached the hub did not prove the build\n%s", log.String())
	}
	if _, err := os.Stat(UpgradeFile(control)); !os.IsNotExist(err) {
		t.Fatal("the attempt file was kept")
	}
}

// A hub that is unreachable (or busy) during the window extends it, and at
// the ceiling the window ends inconclusive: the build is kept (the guard
// leaves a non-pending attempt alone), satelle status says why, and the
// build is proven once the hub answers, also after a restart.
func TestAnUnreachableHubDuringTheWindowExtendsIt(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	d, clk, code, log, control := windowDriver(t, t0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	unreachable := fmt.Errorf("sweep: pull: %w", hub.ErrUnreachable)
	clk.set(at(20))
	d.afterSweep(nil)
	clk.set(at(60))
	d.afterSweep(unreachable) // the hub timed out this sweep; reach answered
	clk.set(at(100))
	d.afterSweep(fmt.Errorf("claim: %w", hub.ErrBusy)) // the hub shed it: no proof, and never a failure
	clk.set(at(119))
	d.afterSweep(unreachable)
	clk.set(at(125))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("a hub that did not answer failed the window (exit %d)\n%s", c, log.String())
	}
	a, _ := ReadAttempt(control)
	if a == nil || a.State != AttemptPending || !strings.Contains(a.Unproven, "the hub did not answer 3 sweeps (unreachable or busy, last at 2026-12-21T00:17:59Z)") || !strings.Contains(a.Unproven, "1 of 3 reached the hub") {
		t.Fatalf("attempt %+v", a)
	}
	// The hub stays away until the ceiling: inconclusive, never a rollback.
	clk.set(at(31 * 60))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("the ceiling rolled the build back (exit %d)\n%s", c, log.String())
	}
	a, _ = ReadAttempt(control)
	if a == nil || a.State != AttemptInconclusive || !strings.Contains(a.UnprovenLine(), "ended inconclusive at 2026-12-21T00:46:00Z") ||
		!strings.Contains(a.UnprovenLine(), "the hub did not answer") {
		t.Fatalf("attempt at the ceiling %+v", a)
	}
	if !strings.Contains(log.String(), "the window ends inconclusive, the build is kept") {
		t.Fatalf("log:\n%s", log.String())
	}
	// A restart of the same build reopens the window; nothing is rolled back.
	d2 := &Driver{Factory: d.Factory, Control: control, Log: log, Reload: d.Reload, Build: d.Build, Clock: clk.now,
		HealthTick: time.Millisecond, Exit: d.Exit, Notify: d.Notify}
	d2.settleAttempt()
	if d2.window() == nil {
		t.Fatalf("an inconclusive attempt was not reopened\n%s", log.String())
	}
	if c := guardOnce(d2, code); c != 0 {
		t.Fatalf("exit %d after the ceiling", c)
	}
	for range HealthSweeps {
		d2.afterSweep(nil)
	}
	if !upgradedRecorded(t, d2) {
		t.Fatalf("the build was not proven once the hub answered\n%s", log.String())
	}
	if _, err := os.Stat(UpgradeFile(control)); !os.IsNotExist(err) {
		t.Fatal("the attempt file was kept")
	}
}

// A build that fails its own checks is rolled back as before, also when a
// sweep is running or the hub missed one.
func TestALocalFailureInTheWindowStillRollsBack(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	d, clk, code, log, control := windowDriver(t, t0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	clk.set(at(20))
	d.afterSweep(nil)
	clk.set(at(50))
	d.afterSweep(fmt.Errorf("sweep: pull: %w", hub.ErrUnreachable))
	clk.set(at(80))
	d.afterSweep(errors.New("policy: the applied revision is refused: unknown key [driver] frobnicate"))
	clk.set(at(100))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("exit %d before the deadline", c)
	}
	d.sweepBegan()
	clk.set(at(121))
	if c := guardOnce(d, code); c != ExitUnhealthy {
		t.Fatalf("a build that failed its own checks was not rolled back (exit %d)\n%s", c, log.String())
	}
	if !strings.Contains(log.String(), "1 sweeps failed its own checks, the last: policy: the applied revision is refused") {
		t.Fatalf("log:\n%s", log.String())
	}
	if a, _ := ReadAttempt(control); a == nil || a.State != AttemptPending {
		t.Fatalf("the guard needs the pending attempt: %+v", a)
	}
}

// A window in which the build never swept at all is no evidence of a slow
// build: it fails at the deadline as before.
func TestAWindowWithNoSweepFailsAtTheDeadline(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	h := newHealth(Attempt{Started: t0.Format(time.RFC3339Nano)}, t0.Add(2*time.Minute), t0)
	if v, _ := h.judge(t0.Add(time.Minute)); v != windowOpen {
		t.Fatalf("verdict %v before the deadline", v)
	}
	if v, _ := h.judge(t0.Add(121 * time.Second)); v != windowUnhealthy {
		t.Fatalf("verdict %v, want unhealthy", v)
	}
}

// Review of 4568a8a2, U1: a build kept past the ceiling is still judged on
// its own checks: its first failure sets the attempt pending again with that
// failure, and it exits 75 so the guard restores the previous build; status
// shows the failure, not the stale hub reason.
func TestALocalFailureAfterAnInconclusiveWindowRollsBack(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	d, clk, code, log, control := windowDriver(t, t0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	clk.set(at(20))
	d.afterSweep(nil)
	clk.set(at(60))
	d.afterSweep(fmt.Errorf("sweep: pull: %w", hub.ErrUnreachable))
	clk.set(at(31 * 60))
	if c := guardOnce(d, code); c != 0 {
		t.Fatalf("exit %d at the ceiling", c)
	}
	if a, _ := ReadAttempt(control); a == nil || a.State != AttemptInconclusive {
		t.Fatalf("attempt at the ceiling %+v", a)
	}
	clk.set(at(40 * 60))
	d.afterSweep(errors.New("self-test: the ledger schema \"4\" is refused"))
	if c := guardOnce(d, code); c != ExitUnhealthy {
		t.Fatalf("a build failing its own checks after the ceiling was kept (exit %d)\n%s", c, log.String())
	}
	a, _ := ReadAttempt(control)
	if a == nil || a.State != AttemptPending || !strings.Contains(a.Failed, "self-test: the ledger schema '4' is refused") {
		t.Fatalf("the guard needs the attempt pending with the failure: %+v", a)
	}
	if line := a.UnprovenLine(); !strings.Contains(line, "failed its own checks") || strings.Contains(line, "hub did not answer") {
		t.Fatalf("status line %q", line)
	}
	if desc := a.Describe(); !strings.Contains(desc, "pending upgrade") || !strings.Contains(desc, "failed its own checks") {
		t.Fatalf("doctor line %q", desc)
	}
}

// Review of 4568a8a2: a build whose sweeps only ever wait for the applied
// policy is not kept on that basis, also with a sweep running at the
// deadline.
func TestABuildOnlyWaitingForThePolicyIsNotKept(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 0, 16, 0, 0, time.UTC)
	d, clk, code, log, control := windowDriver(t, t0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	d.policyWait("policy: waiting for the applied revision")
	for s := 20; s < 120; s += 40 {
		clk.set(at(s))
		d.afterSweep(nil)
	}
	clk.set(at(115))
	d.sweepBegan()
	clk.set(at(121))
	if c := guardOnce(d, code); c != ExitUnhealthy {
		t.Fatalf("a build only waiting for the policy was kept (exit %d)\n%s", c, log.String())
	}
	if !strings.Contains(log.String(), "only waited for the applied policy") {
		t.Fatalf("log:\n%s", log.String())
	}
	if a, _ := ReadAttempt(control); a == nil || a.State != AttemptPending || a.Failed == "" {
		t.Fatalf("attempt %+v", a)
	}
}
