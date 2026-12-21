package driver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// AC5 (story 13): a running serve with [driver] reload = ["binary"] whose
// executable is replaced writes runtime/driver-upgrade.json before exec:
// the from and to digests, the previous binary's path, the candidate (none
// here: no install step recorded this digest) and the deadline, now plus
// [driver] health (default 2m). Without the user unit it warns at reload
// that rollback is best effort (AC12).
func TestReloadWritesTheUpgradeAttemptBeforeExec_AC5_AC12(t *testing.T) {
	for _, tc := range []struct {
		health string
		want   time.Duration
	}{{"", 2 * time.Minute}, {"90s", 90 * time.Second}} {
		t.Run("health="+tc.health, func(t *testing.T) {
			t.Setenv("NOTIFY_SOCKET", "")
			f, _, _ := leasedStory(t)
			control := t.TempDir()
			bin := filepath.Join(t.TempDir(), "satelle")
			fakeSatelle(t, bin, "2.0.0-old")
			r, err := NewReloader(bin, []string{bin, "serve"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Poll = time.Millisecond
			from := r.Running()
			now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
			var log syncLog
			d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Clock: func() time.Time { return now }}
			var at *Attempt
			r.Exec = func(string, []string, []string) error {
				a, err := ReadAttempt(control)
				if err != nil {
					t.Error(err)
				}
				at = a
				return nil
			}
			d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}, Health: tc.health})
			served := make(chan error, 1)
			go func() { served <- d.Serve(t.Context(), 5*time.Millisecond) }()
			time.Sleep(20 * time.Millisecond)
			fakeSatelle(t, bin, "2.0.0-new")
			select {
			case err := <-served:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("serve did not re-execute\n%s", log.String())
			}
			to, _ := Digest(bin)
			if at == nil || at.State != AttemptPending || at.From != from || at.To != to || at.Path != bin || at.Prev != bin+".prev" ||
				at.Candidate != "" || at.Deadline != now.Add(tc.want).Format(time.RFC3339Nano) || at.Health != tc.want.String() || at.PID != os.Getpid() {
				t.Fatalf("attempt at exec: %+v (want from %.12s to %.12s, deadline %s)", at, from, to, now.Add(tc.want))
			}
			if !strings.Contains(log.String(), "reload: warning: rollback is best effort") {
				t.Fatalf("no best-effort warning at reload:\n%s", log.String())
			}
		})
	}
}

// AC6 (story 13): the health window counts only sweeps that reach the hub:
// a 90s outage inside the window counts nothing and moves the deadline by
// the outage, so the build is not rolled back; three sweeps that reach the
// hub complete it.
func TestHealthWindowMovesByAnOutage_AC6(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h := &health{deadline: t0.Add(2 * time.Minute)}
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	if h.tick(true, sweepOK, "", at(10)) {
		t.Fatal("complete after one sweep")
	}
	for s := 60; s < 150; s += 5 { // the hub is unreachable from 60s to 150s: a 90s outage across the deadline
		if h.tick(false, sweepNeutral, "", at(s)) {
			t.Fatal("an unreachable tick completed the window")
		}
		if h.expired(at(s + 4)) {
			t.Fatalf("expired at %ds during the outage; due %s", s+4, h.due(at(s+4)))
		}
	}
	if h.count() != 1 {
		t.Fatalf("%d sweeps counted, want 1", h.count())
	}
	if h.tick(true, sweepLocal, "self-test failed", at(150)) || h.count() != 1 { // the hub is back; this sweep failed: nothing counts
		t.Fatal("a failed sweep counted")
	}
	if want := t0.Add(2*time.Minute + 90*time.Second); !h.due(at(150)).Equal(want) {
		t.Fatalf("deadline %s, want %s (moved by the 90s outage)", h.due(at(150)), want)
	}
	if h.tick(true, sweepOK, "", at(160)) {
		t.Fatal("complete after two sweeps")
	}
	if h.expired(at(205)) {
		t.Fatal("expired inside the moved deadline")
	}
	if !h.tick(true, sweepOK, "", at(205)) {
		t.Fatal("three sweeps that reach the hub did not complete the window")
	}
	h.settle()
	if h.expired(at(10_000)) {
		t.Fatal("a settled window expired")
	}
	if !(&health{deadline: t0}).expired(at(1)) {
		t.Fatal("an unproven window past its deadline is not expired")
	}
}

// AC6 (story 13): a re-execution due while the hub is unreachable waits for
// it (logged once), and goes ahead once the hub is back.
func TestReexecutionWaitsForAnUnreachableHub_AC6(t *testing.T) {
	f, _, _ := leasedStory(t)
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-old")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = time.Millisecond
	var execs atomic.Int32
	r.Exec = func(string, []string, []string) error { execs.Add(1); return nil }
	var down atomic.Bool
	down.Store(true)
	var probes atomic.Int32
	var log syncLog
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, Reload: r,
		Hub: func() error {
			probes.Add(1)
			if down.Load() {
				return errors.New("dial tcp: connection refused")
			}
			return nil
		}}
	d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}})
	fakeSatelle(t, bin, "2.0.0-new")
	served := make(chan error, 1)
	go func() { served <- d.Serve(t.Context(), 5*time.Millisecond) }()
	for deadline := time.Now().Add(10 * time.Second); probes.Load() < 10; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the hub was probed %d times\n%s", probes.Load(), log.String())
		}
	}
	if execs.Load() != 0 {
		t.Fatal("re-executed while the hub was unreachable")
	}
	if n := strings.Count(log.String(), "the re-execution waits: the hub is unreachable"); n != 1 {
		t.Fatalf("the wait was logged %d times:\n%s", n, log.String())
	}
	down.Store(false)
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not re-execute once the hub was back\n%s", log.String())
	}
	if execs.Load() != 1 {
		t.Fatalf("%d execs", execs.Load())
	}
}

// AC7 (story 13): a new build that has not completed its window by the
// deadline exits with status 75; the watchdog is pinged once per completed
// sweep (WATCHDOG=1), so a build whose sweeps stop is killed by systemd.
func TestAnUnprovenBuildExits75AndPingsTheWatchdogPerSweep_AC7(t *testing.T) {
	f, _, _ := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-new")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The re-executed image: its attempt is pending, to its own digest. Its
	// sweeps fail (no policy in this control checkout), so none counts.
	a := Attempt{State: AttemptPending, From: strings.Repeat("1", 64), To: r.Running(), Path: bin, Prev: bin + ".prev",
		Deadline: time.Now().Add(150 * time.Millisecond).Format(time.RFC3339Nano)}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var code atomic.Int32
	var mu sync.Mutex
	var pings []string
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, HealthTick: 5 * time.Millisecond,
		Exit:   func(c int) { code.Store(int32(c)); cancel() },
		Notify: func(s string) error { mu.Lock(); pings = append(pings, s); mu.Unlock(); return nil }}
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	if code.Load() != ExitUnhealthy {
		t.Fatalf("exit status %d, want %d\n%s", code.Load(), ExitUnhealthy, log.String())
	}
	if !strings.Contains(log.String(), "did not complete 3 sweeps that reach the hub") {
		t.Fatalf("log:\n%s", log.String())
	}
	sweeps := strings.Count(log.String(), "sweep:")
	mu.Lock()
	defer mu.Unlock()
	if len(pings) < 3 || len(pings) < sweeps || len(pings) > sweeps+1 {
		t.Fatalf("%d watchdog pings for %d completed sweeps", len(pings), sweeps)
	}
	for _, p := range pings {
		if p != "WATCHDOG=1" {
			t.Fatalf("ping %q", p)
		}
	}
	if _, err := os.Stat(UpgradeFile(control)); err != nil {
		t.Fatal("the attempt file was removed by an unproven build: the guard needs it")
	}
}

// AC7 (story 13): the default watchdog ping is sd_notify's WATCHDOG=1 on
// NOTIFY_SOCKET (a no-op without one).
func TestNotifySendsTheWatchdogPing_AC7(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := SdNotify("WATCHDOG=1"); err != nil {
		t.Fatalf("without a socket: %v", err)
	}
	path := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Skipf("unixgram: %v", err)
	}
	defer conn.Close()
	t.Setenv("NOTIFY_SOCKET", path)
	if err := SdNotify("WATCHDOG=1"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "WATCHDOG=1" {
		t.Fatalf("read %q %v", buf[:n], err)
	}
}

// AC8, AC10 (story 13): the restored build, started after the guard rolled
// the attempt back, records driver.rolled-back (the to digest and the exit
// status the service reported) and removes the file; that build is not
// tried again while the executable holds it, and is once the content
// changes.
func TestTheRestoredBuildRecordsTheRollbackAndRefusesTheFailedBuild_AC8_AC10(t *testing.T) {
	f, _, _ := leasedStory(t)
	control := t.TempDir()
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	fakeSatelle(t, bin, "2.0.0-bad")
	bad, _ := Digest(bin)
	fakeSatelle(t, bin, "2.0.0-good") // restored by the guard
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := Attempt{State: AttemptRolledBack, From: r.Running(), To: bad, Path: bin, Prev: bin + ".prev", Host: "factory-host",
		Deadline: time.Now().Format(time.RFC3339Nano), Status: "exit-code: exited 75"}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r}
	d.settleAttempt()
	if _, err := os.Stat(UpgradeFile(control)); !os.IsNotExist(err) {
		t.Fatalf("the attempt file was kept: %v\n%s", err, log.String())
	}
	s, _ := f.Snapshot()
	var rb map[string]any
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverRolledBack {
			_ = json.Unmarshal([]byte(e.Evidence), &rb)
		}
	}
	if rb == nil || rb["to"] != bad || rb["from"] != r.Running() || rb["status"] != "exit-code: exited 75" || rb["host"] != "factory-host" {
		t.Fatalf("driver.rolled-back %v\n%s", rb, log.String())
	}
	on := kernel.Driver{Reload: []string{kernel.ReloadBinary}}
	var logged []string
	logf := func(format string, a ...any) { logged = append(logged, format) }
	// The first sweeps see the restored build itself on disk (the guard put
	// it back): nothing reloads, and the failed build stays refused.
	for range 3 {
		if rl := r.due(on, logf); rl != nil {
			t.Fatalf("the restored build reloads into itself: %+v", rl)
		}
	}
	fakeSatelle(t, bin, "2.0.0-bad") // the failing build is back on disk
	if got, _ := Digest(bin); got != bad {
		t.Fatal("fixture: the bad build's content differs")
	}
	for range 3 {
		if rl := r.due(on, logf); rl != nil {
			t.Fatalf("the rolled-back build is tried again: %+v", rl)
		}
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "the service's guard rolled it back") {
		t.Fatalf("logged %q", logged)
	}
	fakeSatelle(t, bin, "2.0.1") // the executable's content changes
	if rl := r.due(on, logf); rl == nil {
		t.Fatal("a new build after the rolled-back one is not tried")
	}
}

// AC6 (story 13): a pending attempt to the build this process runs opens
// its health window; three sweeps that reach the hub record driver.upgraded
// with host, from, to, build commit and candidate, and remove the file.
func TestThreeSweepsThatReachTheHubRecordDriverUpgraded_AC6(t *testing.T) {
	f, _, _ := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-new")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	from := strings.Repeat("1", 64)
	a := Attempt{State: AttemptPending, From: from, To: r.Running(), Path: bin, Prev: bin + ".prev", Host: "factory-host",
		Deadline: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Build: Build{Version: "2.0.0-new", Commit: revB},
		Notify: func(string) error { return nil }}
	d.settleAttempt()
	if d.window() == nil {
		t.Fatalf("no health window\n%s", log.String())
	}
	for i := range HealthSweeps {
		if _, err := os.Stat(UpgradeFile(control)); err != nil {
			t.Fatalf("the attempt file is gone after %d sweeps", i)
		}
		d.afterSweep(nil) // a completed sweep that reached the hub (the local ledger)
	}
	if _, err := os.Stat(UpgradeFile(control)); !os.IsNotExist(err) {
		t.Fatalf("the attempt file was kept\n%s", log.String())
	}
	s, _ := f.Snapshot()
	var up map[string]any
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverUpgraded {
			_ = json.Unmarshal([]byte(e.Evidence), &up)
		}
	}
	if up == nil || up["host"] != "factory-host" || up["from"] != from || up["to"] != r.Running() || up["commit"] != revB {
		t.Fatalf("driver.upgraded %v", up)
	}
	if d.window() != nil {
		t.Fatal("the window is still open")
	}
}

// AC1, AC4 (story service-guard): the unit runs the guard with /bin/sh, so
// a guard script without the execute bit guards rollback; a directory in its
// place, or no guard, leaves rollback best effort.
func TestRollbackGuardTakesANonExecutableGuardScript_AC1_AC4(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	for _, p := range []string{bin, bin + PrevSuffix} {
		if err := os.WriteFile(p, []byte("build"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"NOTIFY_SOCKET": "/run/user/1000/systemd/notify", "WATCHDOG_USEC": "300000000"}
	getenv := func(k string) string { return env[k] }
	guard := filepath.Join(dir, GuardName)
	if ok, why := RollbackGuard(bin, getenv); ok || !strings.Contains(why, "no guard script "+guard) {
		t.Fatalf("without a guard: %v %q", ok, why)
	}
	if err := os.Mkdir(guard, 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, why := RollbackGuard(bin, getenv); ok || !strings.Contains(why, "no guard script "+guard) {
		t.Fatalf("a directory in place of the guard: %v %q", ok, why)
	}
	if err := os.Remove(guard); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(guard, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, why := RollbackGuard(bin, getenv); !ok || why != "" {
		t.Fatalf("a 0644 guard script: %v %q", ok, why)
	}
}

func TestAC2ASweepWaitingForTheAppliedPolicyDoesNotCountTowardsTheHealthWindow(t *testing.T) {
	f, _, _ := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.0.0-new")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := Attempt{State: AttemptPending, From: strings.Repeat("1", 64), To: r.Running(), Path: bin, Prev: bin + ".prev", Host: "factory-host",
		Deadline: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Build: Build{Version: "2.0.0-new", Commit: revB},
		Notify: func(string) error { return nil }}
	d.settleAttempt()
	d.policyWait("policy: waiting for the applied revision")
	for range HealthSweeps + 1 {
		d.afterSweep(nil)
	}
	if _, err := os.Stat(UpgradeFile(control)); err != nil || d.window() == nil {
		t.Fatalf("AC2: sweeps waiting for the applied policy counted towards the health window\n%s", log.String())
	}
	if next := d.Next(); next.IsZero() || next.After(time.Now().Add(time.Minute+time.Second)) {
		t.Fatalf("AC2: no retry is scheduled while waiting for the applied policy (next %v)", next)
	}
	d.policyWait("")
	for range HealthSweeps {
		d.afterSweep(nil)
	}
	if _, err := os.Stat(UpgradeFile(control)); !os.IsNotExist(err) {
		t.Fatalf("the window did not complete once the policy loaded\n%s", log.String())
	}
}
