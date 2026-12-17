package driver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3ReloadIsHeldWhileTheNewBuildRejectsTheAppliedPolicy(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.2.0")
	r, err := NewReloader(bin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	running := r.Running()
	const diagnostic = "error: .satelle/workflows/release.toml:stations[\"approved-prs\"].select.workflow: ambiguous selection"
	rejects := map[string]bool{"rev-a": true}
	var admitted []string
	r.Admit = func(path, rev string) error {
		admitted = append(admitted, path+" "+rev)
		if rejects[rev] {
			return errors.New(diagnostic)
		}
		return nil
	}
	var holds []*ReloadHold
	r.OnHold = func(h *ReloadHold) { holds = append(holds, h) }
	var logged []string
	logf := func(format string, a ...any) { logged = append(logged, fmt.Sprintf(format, a...)) }
	on := kernel.Driver{Reload: []string{kernel.ReloadBinary}}
	r.revision = "rev-a"
	fakeSatelle(t, bin, "2.3.0")
	for range 3 {
		if rl := r.due(on, logf); rl != nil {
			t.Fatalf("a build that rejects the applied policy is due: %+v", rl)
		}
	}
	if r.Running() != running || len(admitted) != 1 || admitted[0] != bin+" rev-a" {
		t.Fatalf("running %.12s, admitted %v", r.Running(), admitted)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "reload: held") || !strings.Contains(logged[0], diagnostic) ||
		!strings.Contains(logged[0], "keeps running its current build") {
		t.Fatalf("logged %q", logged)
	}
	h := r.Held()
	if len(holds) != 1 || h == nil || holds[0] != h || h.Diagnostic != diagnostic || h.Revision != "rev-a" || h.Path != bin || h.Digest == running ||
		!strings.Contains(h.Describe(), diagnostic) || !strings.Contains(h.Describe(), "rejects the applied policy") {
		t.Fatalf("hold %+v (%d recorded)", h, len(holds))
	}
	r.revision = "rev-b"
	if rl := r.due(on, logf); rl == nil {
		t.Fatal("the build is not due once the applied policy it accepts is in force")
	}
	if r.Held() != nil || len(holds) != 2 || holds[1] != nil {
		t.Fatalf("the hold was not cleared: %+v", holds)
	}
}

func TestAC3TheReloadHoldIsRecordedInTheRuntimeRecordThatStatusReads(t *testing.T) {
	control := t.TempDir()
	d := &Driver{Control: control, Log: &syncLog{}}
	d.recordRuntime(false)
	h := &ReloadHold{Path: "/bin/satelle", Digest: strings.Repeat("a", 64), Revision: "rev-a", Diagnostic: "error: x: y", Since: "2026-12-17T00:00:00Z"}
	d.recordReloadHold(h)
	rt, err := ReadRuntime(control)
	if err != nil {
		t.Fatal(err)
	}
	if rt.PID != os.Getpid() || rt.ReloadHold == nil || *rt.ReloadHold != *h {
		t.Fatalf("runtime %+v", rt)
	}
	d.recordReloadHold(nil)
	if rt, err = ReadRuntime(control); err != nil || rt.ReloadHold != nil {
		t.Fatalf("runtime %+v %v", rt, err)
	}
}

func TestAC3ServeKeepsItsBuildAndRecordsTheHoldWhenTheNewBuildRejectsTheAppliedPolicy(t *testing.T) {
	f, control := appliedControl(t, "")
	s, err := f.Snapshot()
	if err != nil || s.Policy == nil {
		t.Fatalf("applied policy: %v", err)
	}
	applied := s.Policy.Revision
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.2.0")
	r, err := NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = 5 * time.Millisecond
	running := r.Running()
	const diagnostic = `error: .satelle/workflows/release.toml:stations["approved-prs"].select.workflow: ambiguous selection`
	var mu sync.Mutex
	var admitted []string
	accept := false
	r.Admit = func(path, rev string) error {
		mu.Lock()
		defer mu.Unlock()
		admitted = append(admitted, path+" "+rev)
		if !accept {
			return errors.New(diagnostic)
		}
		return nil
	}
	var execs atomic.Int32
	r.Exec = func(string, []string, []string) error { execs.Add(1); return nil }
	var log syncLog
	var sweeps atomic.Int32
	d := &Driver{Factory: f, Control: control, Log: &log, Reload: r, Notify: func(string) error { sweeps.Add(1); return nil }}
	served := make(chan error, 1)
	go func() { served <- d.Serve(t.Context(), 10*time.Millisecond) }()
	waitFor(t, "the applied [driver] settings", func() bool { _, ok := d.driverSettings(); return ok })
	waitFor(t, "the runtime record", func() bool { _, err := ReadRuntime(control); return err == nil })

	fakeSatelle(t, bin, "2.3.0")
	waitFor(t, "the reload hold in the runtime record", func() bool {
		rt, err := ReadRuntime(control)
		return err == nil && rt.ReloadHold != nil
	})
	heldAt := sweeps.Load()
	waitFor(t, "three more sweeps and reload checks past the hold", func() bool { return sweeps.Load() >= heldAt+3 })
	if execs.Load() != 0 {
		t.Fatalf("serve re-executed into a build that rejects the applied policy\n%s", log.String())
	}
	select {
	case err := <-served:
		t.Fatalf("serve stopped while the reload is held: %v\n%s", err, log.String())
	default:
	}
	mu.Lock()
	seen := append([]string(nil), admitted...)
	mu.Unlock()
	if len(seen) != 1 || seen[0] != bin+" "+applied {
		t.Fatalf("admitted %v, want once at the applied revision %s", seen, applied)
	}
	rt, err := ReadRuntime(control)
	if err != nil {
		t.Fatal(err)
	}
	h := rt.ReloadHold
	if rt.PID != os.Getpid() || rt.Digest != running || h == nil || h.Revision != applied || h.Path != bin || h.Diagnostic != diagnostic ||
		h.Digest == running || h.Since == "" {
		t.Fatalf("runtime record %+v, hold %+v", rt, h)
	}
	if !strings.Contains(log.String(), "reload: held") || !strings.Contains(log.String(), diagnostic) {
		t.Fatalf("log lacks the hold:\n%s", log.String())
	}

	mu.Lock()
	accept = true
	mu.Unlock()
	fakeSatelle(t, bin, "2.3.1")
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not re-execute into a build that accepts the applied policy\n%s", log.String())
	}
	if execs.Load() != 1 {
		t.Fatalf("exec calls %d", execs.Load())
	}
	if rt, err := ReadRuntime(control); err != nil || rt.ReloadHold != nil {
		t.Fatalf("the hold was not cleared from the runtime record: %+v %v", rt, err)
	}
}
