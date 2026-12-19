package integration

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var housekeeping = []string{"maintenance", "gc", "repack", "prune", "pack-refs", "reflog", "commit-graph", "multi-pack-index"}

func housekeepingChildren(t *testing.T, f *hostFixture, repo string, named ...string) []string {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace2.json")
	saved := f.env
	f.env = append(slices.Clone(saved), append([]string{"GIT_TRACE2_EVENT=" + trace}, named...)...)
	defer func() { f.env = saved }()
	writeFile(t, filepath.Join(repo, "notes", time.Now().Format("150405.000000000")), "a change\n")
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "a change")
	f.git(repo, "gc", "--auto")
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
	f := newHostFixture(t)
	repo := filepath.Join(f.root, "old", "tools")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	f.git(repo, "config", "maintenance.auto", "true")
	f.git(repo, "config", "maintenance.autoDetach", "false")
	f.git(repo, "config", "gc.auto", "1")
	f.git(repo, "config", "gc.autoDetach", "false")
	if got := housekeepingChildren(t, f, repo, "GIT_CONFIG_COUNT=1"); len(got) == 0 {
		t.Fatal("AC1: without the fixture's git configuration a commit starts no automatic maintenance, so the trace observes nothing")
	}
	if got := housekeepingChildren(t, f, repo); len(got) != 0 {
		t.Errorf("AC1: the fixture's git commands started automatic maintenance or gc: %v", got)
	}
}

func TestAC2TreeStateIgnoresGitLockFilesAndEntriesThatVanish(t *testing.T) {
	f := newHostFixture(t)
	repo := filepath.Join(f.root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README.md"), "fixture\n")
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "fixture")
	lock := filepath.Join(repo, ".git", "objects", "maintenance.lock")

	before := treeState(t, true, repo)
	writeFile(t, lock, "")
	if d := diffStates(before, treeState(t, true, repo)); len(d) != 0 {
		t.Errorf("AC2: a lock file that appeared under .git is a difference: %v", d)
	}
	before = treeState(t, true, repo)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if d := diffStates(before, treeState(t, true, repo)); len(d) != 0 {
		t.Errorf("AC2: a lock file that vanished under .git is a difference: %v", d)
	}

	if _, ok, err := entryState(filepath.Join(repo, ".git", "objects", "vanished"), true); ok || err != nil {
		t.Errorf("AC2: an entry that vanished while it was read is present (%v) or fails (%v)", ok, err)
	}

	writeFile(t, filepath.Join(repo, "work.lock"), "")
	if _, ok := treeState(t, true, repo)[filepath.Join(repo, "work.lock")]; !ok {
		t.Error("AC2: a .lock file outside .git is left out of the tree")
	}
}

func TestAC3TreeStateComparesAFixtureRepositoryFiftyTimesWhileGitLocksChurn(t *testing.T) {
	f := newHostFixture(t)
	repo := filepath.Join(f.root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README.md"), "fixture\n")
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "fixture")
	locks := []string{
		filepath.Join(repo, ".git", "objects", "maintenance.lock"),
		filepath.Join(repo, ".git", "index.lock"),
		filepath.Join(repo, ".git", "refs", "heads", "main.lock"),
	}
	before := treeState(t, true, repo)

	stop := make(chan struct{})
	var churn sync.WaitGroup
	churn.Add(1)
	go func() {
		defer churn.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, lock := range locks {
				os.WriteFile(lock, nil, 0o644)
				os.Remove(lock)
			}
		}
	}()
	defer func() { close(stop); churn.Wait() }()

	for i := range 50 {
		if d := diffStates(before, treeState(t, true, repo)); len(d) != 0 {
			t.Fatalf("AC3: comparison %d of 50 failed while git's lock files churned: %v", i+1, d)
		}
	}
}
