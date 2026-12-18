package gate

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const helperEnv = "SATELLE_GATE_TEST_HELPER"

func scratchRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("-c", "user.name=T", "-c", "user.email=t@e.org", "commit", "--allow-empty", "-qm", "base")
	return dir, run("rev-parse", "HEAD")
}

func alive(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	return len(fields) > 0 && fields[0] != "Z"
}

func waitGone(t *testing.T, what string, pids ...int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		left := false
		for _, pid := range pids {
			left = left || alive(pid)
		}
		if !left {
			return
		}
	}
	for _, pid := range pids {
		if alive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	t.Fatalf("%s: a process outlived it (%v)", what, pids)
}

func readPids(t *testing.T, path string) []int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, f := range strings.Fields(string(b)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("pids %q", b)
		}
		pids = append(pids, n)
	}
	return pids
}

func scratchLeft(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		for _, prefix := range []string{ScratchPrefix, "go-build", "Test"} {
			if strings.HasPrefix(e.Name(), prefix) {
				left = append(left, e.Name())
			}
		}
	}
	return left
}

const leaveScratch = `mkdir -p "$TMPDIR/go-build123/b001" "$TMPDIR/TestLeftBehind456/001/ro" && chmod 0555 "$TMPDIR/TestLeftBehind456/001/ro"; `

func TestAC1ACheckThatEndsLeavesNoScratch(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	repo, rev := scratchRepo(t)
	for _, tt := range []struct {
		name, command, result string
	}{
		{"passes", leaveScratch + "exit 0", "pass"},
		{"fails", leaveScratch + "exit 1", "reject"},
		{"times out", leaveScratch + "sleep 30", "reject"},
	} {
		c := check{command: tt.command, timeout: time.Second}
		r := factory.CheckResult{Gate: "unit", Result: "pass", Revision: rev}
		out := c.detached(t.Context(), repo, repo, &r)
		if r.Result != tt.result {
			t.Fatalf("AC1 %s: %+v %s", tt.name, r, out)
		}
		if left := scratchLeft(t, root); len(left) != 0 {
			t.Fatalf("AC1 %s: left under the scratch root: %v", tt.name, left)
		}
	}
}

func TestHelperDetachedDriver(t *testing.T) {
	if os.Getenv(helperEnv) == "" {
		return
	}
	c := check{command: leaveScratch + `(trap '' TERM; sleep 120) & echo "$$ $!" > "$READY.tmp" && mv "$READY.tmp" "$READY"; sleep 120`, timeout: 5 * time.Minute}
	r := factory.CheckResult{Gate: "unit", Result: "pass", Revision: os.Getenv("REVISION")}
	c.detached(context.Background(), os.Getenv("REPO"), os.Getenv("REPO"), &r)
}

func TestAC1TheSweepRemovesTheScratchOfAKilledDriver(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, rev := scratchRepo(t)
	ready := filepath.Join(t.TempDir(), "ready")
	driver := exec.Command(os.Args[0], "-test.run=^TestHelperDetachedDriver$", "-test.count=1")
	driver.Env = append(os.Environ(), helperEnv+"=1", "TMPDIR="+root, "REPO="+repo, "REVISION="+rev, "READY="+ready)
	if err := driver.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = driver.Process.Kill()
			t.Fatal("the helper driver never started its check")
		}
	}
	pids := readPids(t, ready)
	t.Cleanup(func() {
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	if pgid, _ := syscall.Getpgid(pids[0]); pgid != pids[0] {
		t.Fatalf("AC2: the check shell %d leads no group of its own (%d)", pids[0], pgid)
	}
	if removed, err := SweepScratch(root, time.Minute, time.Now().Add(2*time.Minute)); err != nil || len(removed) != 0 {
		t.Fatalf("AC1: a live check's directory was swept: %v %v", removed, err)
	}
	if err := driver.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = driver.Wait()
	if !alive(pids[0]) || !alive(pids[1]) {
		t.Fatalf("the check did not survive its killed driver, so nothing tests the sweep: %v", pids)
	}
	if removed, err := SweepScratch(root, time.Minute, time.Now()); err != nil || len(removed) != 0 {
		t.Fatalf("AC1: a directory younger than the longest timeout was swept: %v %v", removed, err)
	}
	removed, err := SweepScratch(root, time.Minute, time.Now().Add(2*time.Minute))
	if err != nil || len(removed) != 1 {
		t.Fatalf("AC1: sweep: %v %v", removed, err)
	}
	if left := scratchLeft(t, root); len(left) != 0 {
		t.Fatalf("AC1: left under the scratch root: %v", left)
	}
	waitGone(t, "AC1: the swept check", pids...)
}

func TestAC1TheSweepKeepsWhatALiveCheckHoldsAndLegacyDirectoriesForADay(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	make := func(name string, lock bool, age time.Duration) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, "go-build1"), 0o700); err != nil {
			t.Fatal(err)
		}
		if lock {
			if err := os.WriteFile(filepath.Join(dir, scratchLockName), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(dir, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	held := make(ScratchPrefix+"held", true, time.Hour)
	f, err := holdScratch(held)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Chtimes(held, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	dead := make(ScratchPrefix+"dead", true, time.Hour)
	young := make(ScratchPrefix+"young", true, time.Second)
	legacy := make(ScratchPrefix+"legacy", false, time.Hour)
	oldLegacy := make(ScratchPrefix+"old-legacy", false, 25*time.Hour)
	other := make("unrelated", false, 48*time.Hour)
	removed, err := SweepScratch(root, 15*time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(removed, " ") != dead+" "+oldLegacy && strings.Join(removed, " ") != oldLegacy+" "+dead {
		t.Fatalf("removed %v", removed)
	}
	for _, kept := range []string{held, young, legacy, other} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed", kept)
		}
	}
}
