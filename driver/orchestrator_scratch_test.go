package driver

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type scratchRecord struct {
	Session, LastEvent string
	Recorded           bool
}

func orchestratorScratch(t *testing.T, d *Driver, session string, rec scratchRecord) string {
	t.Helper()
	dir := hook.ScratchDir(d.runtime(), session)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rec)
	sessions := filepath.Join(d.runtime(), "hook", "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, session+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startScript(t *testing.T, dir string, relative bool) <-chan error {
	t.Helper()
	script := filepath.Join(dir, "attention.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nwhile :; do sleep 0.1; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	if relative {
		cmd = exec.Command("sh", "./attention.sh")
		cmd.Dir = dir
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill() })
	return done
}

func waitForScript(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(ScriptProcesses(dir)) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("AC5: no script is found as started from %s", dir)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestScratchAC5TheSweepRemovesAnEndedOrStaleOrchestratorScratchAndEndsItsScripts(t *testing.T) {
	d := &Driver{Control: testutil.TempDir(t)}
	now := time.Now().UTC()
	ended := orchestratorScratch(t, d, "orc-ended", scratchRecord{Session: "orc-ended", LastEvent: now.Format(time.RFC3339), Recorded: true})
	stale := orchestratorScratch(t, d, "orc-stale", scratchRecord{Session: "orc-stale", LastEvent: now.Add(-7 * time.Hour).Format(time.RFC3339)})
	live := orchestratorScratch(t, d, "orc-live", scratchRecord{Session: "orc-live", LastEvent: now.Format(time.RFC3339)})
	byPath := startScript(t, ended, false)
	byCwd := startScript(t, stale, true)
	kept := startScript(t, live, false)
	for _, dir := range []string{ended, stale, live} {
		waitForScript(t, dir)
	}

	d.sweepSessions(context.Background(), sweepStep{Primary: true, State: &factory.State{Items: map[string]*factory.Item{}}})

	for _, dir := range []string{ended, stale} {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatalf("AC5: the scratch directory %s is still there: %v", dir, err)
		}
	}
	for name, done := range map[string]<-chan error{"started by path": byPath, "started from its cwd": byCwd} {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("AC5: the script %s from an ended session's scratch is still running", name)
		}
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("AC5: a live session's scratch was removed: %v", err)
	}
	select {
	case err := <-kept:
		t.Fatalf("AC5: a live session's script was ended: %v", err)
	default:
	}
	if pids := ScriptProcesses(live); len(pids) == 0 {
		t.Fatal("AC5: the live session's script is not found as started from its scratch")
	}
}
