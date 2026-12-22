package integration

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var housekeeping = []string{"maintenance", "gc", "repack", "prune", "pack-refs", "reflog", "commit-graph", "multi-pack-index"}

func housekeepingChildren(t *testing.T, repo string, named ...string) []string {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace2.json")
	writeFile(t, filepath.Join(repo, "notes", time.Now().Format("150405.000000000")), "a change\n")
	for _, args := range [][]string{{"add", "."}, {"commit", "-q", "-m", "a change"}, {"gc", "--auto"}} {
		cmd := fixtureCommand(t, "git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(commandEnv(t, named...), "GIT_TRACE2_EVENT="+trace)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	file, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var started []string
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 1<<16), 1<<20)
	for lines.Scan() {
		var event struct {
			Event string   `json:"event"`
			Argv  []string `json:"argv"`
		}
		if json.Unmarshal(lines.Bytes(), &event) != nil || event.Event != "child_start" || len(event.Argv) < 2 {
			continue
		}
		if slices.Contains(housekeeping, event.Argv[1]) || slices.Contains(event.Argv, "--auto") {
			started = append(started, strings.Join(event.Argv, " "))
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return started
}

func TestAC1FixtureGitCommandsStartNoAutomaticMaintenanceOrGc(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "config", "maintenance.auto", "true")
	git(t, repo, "config", "maintenance.autoDetach", "false")
	git(t, repo, "config", "gc.auto", "1")
	git(t, repo, "config", "gc.autoDetach", "false")
	if got := housekeepingChildren(t, repo, "GIT_CONFIG_COUNT=1"); len(got) == 0 {
		t.Fatal("AC1: without the fixture's git configuration a commit starts no automatic maintenance, so the trace observes nothing")
	}
	if got := housekeepingChildren(t, repo); len(got) != 0 {
		t.Errorf("AC1: the fixture's git commands started automatic maintenance or gc: %v", got)
	}
}
