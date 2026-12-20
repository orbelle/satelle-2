package driver

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/kernel"
)

func installOver(t *testing.T, target, version string) string {
	t.Helper()
	staged := filepath.Join(filepath.Dir(target), ".satelle.new.stage")
	fakeSatelle(t, staged, version)
	prev, err := release.Replace(target, staged)
	if err != nil || prev != target+PrevSuffix {
		t.Fatalf("install over %s: kept %q, %v", target, prev, err)
	}
	return prev
}

func followSweeps(ctx context.Context, s *Sweeps, replaced chan<- struct{}) {
	for ctx.Err() == nil {
		s.After(s.Sweep())
		if s.Between() {
			close(replaced)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestAC1AC2ServeReexecutesOntoTheBuildUpdateInstallsAtItsInstalledPathAndHandsItsSessionsOver(t *testing.T) {
	f, id, clock := leasedStory(t)
	control := t.TempDir()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.2.146")
	r, err := NewReloader(bin, []string{bin, "serve"}, []string{"KEEP=1"})
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = 5 * time.Millisecond
	var execs []string
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Build: Build{Version: "2.2.146"}}
	r.Exec = func(path string, argv, env []string) error {
		d.mu.Lock()
		execs = append(execs, path)
		d.mu.Unlock()
		return nil
	}
	proc, out, err := start(t.Context(), Plan{Start: []string{"sleep", "60"}}, t.TempDir(), nil, io.Discard, noRegister)
	if err != nil || out != started {
		t.Fatalf("session start: %v %v", out, err)
	}
	defer stopGroup(context.Background(), proc.group)
	d.own = map[string]*owned{id: {epoch: 1, agent: "a", principal: "dev", session: id + "-1", redispatch: 1, proc: proc}}
	d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}})
	d.training = true
	clock.Add(100_000)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := d.Begin(ctx)
	defer s.End()
	replaced := make(chan struct{})
	go followSweeps(ctx, s, replaced)

	prev := installOver(t, bin, "2.2.150")
	if _, err := os.Stat(prev); err != nil {
		t.Fatalf("the old build is not kept as %s: %v", prev, err)
	}
	waitFor(t, "the reload to wait for the train pass", func() bool { return strings.Contains(log.String(), "waiting for the train pass") })
	d.mu.Lock()
	early := len(execs)
	d.training = false
	d.mu.Unlock()
	if early != 0 {
		t.Fatal("re-executed while the train pass was in flight")
	}
	select {
	case <-replaced:
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not re-execute onto the installed build\n%s", log.String())
	}
	if len(execs) != 1 || execs[0] != bin {
		t.Fatalf("exec calls %v, want one of %s", execs, bin)
	}
	for _, want := range []string{"reload: its executable " + bin + " changed", "re-executing " + bin, "handing over 1 live session(s): " + id} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	newDigest, _ := Digest(bin)

	if a, err := ReadAttempt(control); err != nil || a == nil || a.To != newDigest {
		t.Fatalf("the reload left no upgrade attempt for the new build: %+v %v", a, err)
	}
	if err := f.AddPrincipal("bob", "joined-host", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}

	r2, err := NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var log2 syncLog
	exited := -1
	d2 := &Driver{Factory: f, Control: control, Log: &log2, Tick: time.Hour, Reload: r2, Build: Build{Version: "2.2.150"}, Actor: "joined-host",
		Notify: func(string) error { return nil }, Exit: func(code int) { exited = code }}
	s2 := d2.Begin(t.Context())
	defer s2.End()
	if d2.window() == nil {
		t.Fatalf("the reloaded serve opened no health window\n%s", log2.String())
	}
	rt, err := ReadRuntime(control)
	if err != nil || rt.Version != "2.2.150" || rt.Digest != newDigest || rt.Path != bin || !rt.Reexec || rt.NoReload {
		t.Fatalf("the host's runtime record after the reload: %+v %v", rt, err)
	}
	if !d2.supervising(id) || !strings.Contains(log2.String(), "adopted session "+id+"-1") {
		t.Fatalf("the live session was not adopted\n%s", log2.String())
	}
	if groupState(proc.group) != live {
		t.Fatal("the live session was stopped by the reload")
	}
	for range HealthSweeps {
		s2.After(nil)
	}
	if d2.window() != nil || exited != -1 {
		t.Fatalf("the reloaded serve's health window did not settle (exit %d)\n%s", exited, log2.String())
	}
	if a, err := ReadAttempt(control); err != nil || a != nil {
		t.Fatalf("the upgrade attempt is still pending: %+v %v", a, err)
	}
	snap, _ := f.Snapshot()
	upgraded := ""
	for _, e := range snap.Events {
		if e.Operation == factory.OpDriverUpgraded {
			upgraded = e.Actor
		}
	}
	if upgraded != "joined-host" || !strings.Contains(log2.String(), "recorded driver.upgraded") {
		t.Fatalf("driver.upgraded recorded by %q, want the serve's own principal joined-host\n%s", upgraded, log2.String())
	}
}

func TestAC1ServeRunningTheBuildKeptAsPrevWatchesTheInstalledPath(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.2.146")
	prev := installOver(t, bin, "2.2.150")
	r, err := NewReloader(prev, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Path != bin {
		t.Fatalf("watches %s, want the installed path %s", r.Path, bin)
	}
	old, _ := Digest(prev)
	if r.Running() != old {
		t.Fatalf("running %.12s, want the kept build %.12s", r.Running(), old)
	}
	r.Probe = func(string) error { return nil }
	rl := r.due(kernel.Driver{Reload: []string{kernel.ReloadBinary}}, t.Logf)
	installed, _ := Digest(bin)
	if rl == nil || rl.digest != installed || !strings.Contains(rl.why, "executable "+bin+" changed") {
		t.Fatalf("the installed build is not due: %+v", rl)
	}
	if got := InstalledPath(filepath.Join(t.TempDir(), "satelle.prev")); !strings.HasSuffix(got, PrevSuffix) {
		t.Fatalf("a .prev with no installed file beside it resolved to %s", got)
	}
}

func TestAC3ServeDoesNotReexecuteWhileTheInstalledBuildIsUnchanged(t *testing.T) {
	f, _, _ := leasedStory(t)
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.2.150")
	r, err := NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	execs := 0
	r.Exec = func(string, []string, []string) error { execs++; return nil }
	var log syncLog
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log, Reload: r}
	d.setSettings(kernel.Driver{Reload: []string{kernel.ReloadBinary}})
	s := d.Begin(t.Context())
	defer s.End()
	for i := range 5 {
		if i == 2 {
			fakeSatelle(t, bin, "2.2.150")
		}
		_ = s.Sweep()
		if s.Between() {
			t.Fatalf("re-executed at sweep %d", i)
		}
	}
	if execs != 0 || strings.Contains(log.String(), "re-executing") {
		t.Fatalf("re-executed %d time(s)\n%s", execs, log.String())
	}
}

func TestAC1AC2NextPacesTheSweepsThatProveAReloadedBuildWithinItsHealthWindow(t *testing.T) {
	f, _, _ := leasedStory(t)
	clock := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	d := &Driver{Factory: f, Control: t.TempDir(), Tick: time.Hour, RetryWait: time.Hour, Clock: func() time.Time { return clock }}
	d.health = &health{deadline: clock.Add(8 * time.Second)}
	paced := func(pace time.Duration) (time.Time, bool) {
		before := time.Now()
		got := d.Next()
		return got, !got.Before(before.Add(pace)) && !got.After(time.Now().Add(pace))
	}
	if got, ok := paced(2 * time.Second); !ok {
		t.Fatalf("AC1: with %d sweeps to prove the build in 8s, the next sweep is due at %s, not 2s after it was asked", HealthSweeps, got)
	}
	d.health.sweeps = HealthSweeps - 1
	if got, ok := paced(4 * time.Second); !ok {
		t.Fatalf("AC1: with one sweep left in 8s, the next sweep is due at %s, not 4s after it was asked", got)
	}
	d.health.deadline = clock
	if got, ok := paced(provingFloor); !ok {
		t.Fatalf("AC1: a window at its deadline put the next sweep at %s, not %s after it was asked", got, provingFloor)
	}
	d.health = nil
	d.RetryWait = 10 * time.Second
	if got := d.Next(); got.Before(time.Now().Add(time.Minute)) {
		t.Fatalf("with nothing to prove or record the next sweep is due at %s, within a minute", got)
	}
	d.unrecorded = true
	if got, ok := paced(d.RetryWait); !ok {
		t.Fatalf("AC2: an unrecorded rollback is retried at %s, not the retry wait %s after it was asked", got, d.RetryWait)
	}
}
