package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4SelfTestChecksTheEmbeddedHelpAndPacks(t *testing.T) {
	var out bytes.Buffer
	if err := runSelfTest(&out); err != nil || !strings.HasPrefix(out.String(), "self-test: passed (") {
		t.Fatalf("AC4: %q %v", out.String(), err)
	}
	if err := versionCommand([]string{"--bogus"}, globals{}); err == nil || !strings.Contains(err.Error(), "--self-test") {
		t.Fatalf("AC4: an unknown version flag: %v", err)
	}
}

func TestAC3UpdateTakesOneMode(t *testing.T) {
	for _, args := range [][]string{{"--check", "--rollback"}, {"--to", "2.1.3", "--check"}, {"extra"}, {"--nope"}} {
		if err := updateCommand(args, globals{}); err == nil || err.Error() != updateUsage {
			t.Errorf("AC3: update %v: %v", args, err)
		}
	}
}

func TestAC7NoNoticeForABuildFromSource(t *testing.T) {
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if got := updateNotice(true); got != "" {
		t.Fatalf("AC7: a dev build printed %q", got)
	}
}

func TestAC6SatelleUpdateInAnAgentSessionIsRefusedNamingTheDeclaredPublishWorkflow(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	for _, args := range [][]string{nil, {"--to", "2.2.191"}} {
		err := updateCommand(args, globals{dir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "CLAUDECODE") || strings.Contains(err.Error(), "workflow") {
			t.Fatalf("AC6: satelle update %v in an agent session with no declared update station: %v", args, err)
		}
	}
	guard, ok := kernel.Process{Workflows: map[string]kernel.Flow{"ship": {Stations: map[string]kernel.Station{
		"roll": {Action: "update", Next: "end"}, "end": {Terminal: true}}}}}.UpdateGuard()
	if !ok {
		t.Fatal("AC6: a workflow with an update station declares no update guard")
	}
	err := updateInAgentSession("CLAUDECODE", &guard)
	if !strings.Contains(err.Error(), "station roll of workflow ship") || !strings.Contains(err.Error(), "CLAUDECODE") {
		t.Fatalf("AC6: the refusal does not name the declaring workflow and station: %v", err)
	}
}
