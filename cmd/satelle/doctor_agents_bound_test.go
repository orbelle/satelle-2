//go:build !race

package main

import (
	"errors"
	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/kernel"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// AC6: a launch that outlives its timeout is reported "timeout after D"
// and its whole process group is killed; a wrong answer and a non-zero
// exit say which, show the last 20 lines and give the fix; a program that
// prints another CLI's identity fails before any launch.
func TestDoctorAgentsLiveFailures(t *testing.T) {
	f := newLiveFixture(t)
	f.pol.Agents["cursor"] = kernel.Agent{Harness: "cursor", Family: "x", Launch: []string{"cursor-agent", "-p", "{prompt}"}}
	f.pol.Rosters["screener"] = []string{"cursor"}
	start := time.Now()
	out, err := f.run(t, "sleep", "wrong", 2*time.Second)
	t.Log(out)
	if !errors.Is(err, agentcheck.ErrFailed) {
		t.Fatalf("AC7: %v\n%s", err, out)
	}
	if time.Since(start) > 15*time.Second {
		t.Errorf("AC6: the timeout did not bound the probe (%s)", time.Since(start))
	}
	gone(t, filepath.Join(f.pids, "performer"))
	for _, want := range []string{
		"live performer: fail: timeout after 2s; fix: sign in with claude auth login, or check the model and flags in agents.claude.launch",
		"live reviewer: fail: wrong answer; fix: sign in with agy login, or check the model and flags in agents.gemini.launch",
		"| hello there",
		"found cursor-agent at " + filepath.Join(f.bin, "cursor-agent") + ", which is not cursor",
		"fail: cursor leaves without an agent: roster:screener",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC6: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "live reviewer: fail: could not start") || strings.Count(out, "live ") != 2 {
		t.Errorf("AC6: cursor must not be launched:\n%s", out)
	}

	out, _ = f.run(t, "fail", "sleep", 2*time.Second)
	gone(t, filepath.Join(f.pids, "reviewer"))
	for _, want := range []string{"live performer: fail: exit 3", "last 20 lines of output:", "| please run /login", "live reviewer: fail: timeout after 2s"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC6: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "| noise 10\n") {
		t.Errorf("AC6: more than the last 20 lines:\n%s", out)
	}
}
