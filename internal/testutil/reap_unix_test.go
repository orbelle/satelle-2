//go:build unix

package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	helperMode = "TESTUTIL_REAP_HELPER"
	helperOut  = "TESTUTIL_REAP_OUT"
)

func startStub(t *testing.T, dir, pidfile string, group bool) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", `sleep 600 & echo $$ $! > "$1"; wait`, "agent.sh", pidfile, dir)
	cmd.Dir = dir
	if group {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, _ := os.ReadFile(pidfile); len(strings.Fields(string(b))) == 2 {
			return
		}
	}
	t.Fatal("the stub never started")
}

func startOrphan(t *testing.T, dir, pidfile string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", `sleep 600 & a=$!; env -i sleep 600 & echo $a $! > "$1.tmp"; mv "$1.tmp" "$1"`, "agent.sh", pidfile)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func stubPids(t *testing.T, out string) []int {
	t.Helper()
	var pids []int
	for _, name := range []string{"grouped", "inline", "orphaned"} {
		b, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(f)
			if err != nil {
				t.Fatal(err)
			}
			pids = append(pids, pid)
		}
	}
	return pids
}

func alive(pids []int) []int {
	all := processes()
	var out []int
	for _, pid := range pids {
		if _, ok := all[pid]; ok {
			out = append(out, pid)
		}
	}
	return out
}

func TestReapHelper(t *testing.T) {
	mode, out := os.Getenv(helperMode), os.Getenv(helperOut)
	if mode == "" {
		return
	}
	t.Cleanup(func() {
		verdict := "dead"
		if left := alive(stubPids(t, out)); len(left) != 0 {
			verdict = "alive"
		}
		_ = os.WriteFile(filepath.Join(out, "verdict"), []byte(verdict), 0o644)
	})
	var dir string
	if mode == "leak" {
		d, err := os.MkdirTemp("", "testutil-leak-")
		if err != nil {
			t.Fatal(err)
		}
		dir = d
	} else {
		dir = TempDir(t)
	}
	startStub(t, dir, filepath.Join(out, "grouped"), true)
	startStub(t, dir, filepath.Join(out, "inline"), false)
	startOrphan(t, dir, filepath.Join(out, "orphaned"))
	_ = os.WriteFile(filepath.Join(out, "binary"), []byte(strconv.Itoa(os.Getpid())), 0o644)
	switch mode {
	case "fail":
		t.Fatal("a failing test leaves its stub running")
	case "hang":
		select {}
	}
}

func runHelper(t *testing.T, mode string, extra ...string) (string, string, error) {
	t.Helper()
	out := t.TempDir()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestReapHelper$", "-test.count=1"}, extra...)...)
	cmd.Env = append(os.Environ(), helperMode+"="+mode, helperOut+"="+out)
	b, err := cmd.CombinedOutput()
	return out, string(b), err
}

func verdict(t *testing.T, out string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, "verdict"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAC4AStubLeftByAFailingTestIsKilledByItsCleanup(t *testing.T) {
	out, log, err := runHelper(t, "fail")
	if err == nil || !strings.Contains(log, "a failing test leaves its stub running") {
		t.Fatalf("the helper test did not fail: %v\n%s", err, log)
	}
	if v := verdict(t, out); v != "dead" {
		t.Fatalf("after the failing test's cleanup the stub is %s\n%s", v, log)
	}
	if left := alive(stubPids(t, out)); len(left) != 0 {
		t.Fatalf("stub processes outlived the test: %v", left)
	}
}

func TestAC1AStubOfAPassingTestIsKilledByItsCleanup(t *testing.T) {
	out, log, err := runHelper(t, "pass")
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	if v := verdict(t, out); v != "dead" {
		t.Fatalf("after the passing test's cleanup the stub is %s\n%s", v, log)
	}
	if dogs := watchdogsOf(t, out); len(dogs) != 0 {
		t.Fatalf("the watchdog outlived its binary: %v", dogs)
	}
}

func watchdogsOf(t *testing.T, out string) []int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, "binary"))
	if err != nil {
		t.Fatal(err)
	}
	var dogs []int
	for pid := range processes() {
		f := fields(pid, "cmdline")
		if len(f) > 4 && f[3] == watchdogName && f[4] == string(b) {
			dogs = append(dogs, pid)
		}
	}
	return dogs
}

func TestAC1AStubOfATimedOutTestIsKilledWhenTheBinaryEnds(t *testing.T) {
	out, log, err := runHelper(t, "hang", "-test.timeout=2s")
	if err == nil || !strings.Contains(log, "test timed out") {
		t.Fatalf("the helper test did not time out: %v\n%s", err, log)
	}
	pids := stubPids(t, out)
	for deadline := time.Now().Add(10 * time.Second); len(alive(pids)) != 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("stub processes outlived the timed-out test: %v\n%s", alive(pids), log)
		}
	}
}

func TestAC3ProcessesLeftAfterTheSuiteAreStoppedAndShown(t *testing.T) {
	out, log, err := runHelper(t, "leak")
	if err == nil || !strings.Contains(log, Leftovers) || !strings.Contains(log, "agent.sh") {
		t.Fatalf("the suite did not show its leftovers: %v\n%s", err, log)
	}
	if left := alive(stubPids(t, out)); len(left) != 0 {
		t.Fatalf("leftovers still run after the suite: %v\n%s", left, log)
	}
}

func TestAC1ReapStopsOnlyWhatNamesTheDirectory(t *testing.T) {
	mine, other := TempDir(t), TempDir(t)
	startStub(t, mine, filepath.Join(other, "grouped"), true)
	startStub(t, other, filepath.Join(other, "inline"), true)
	b, _ := os.ReadFile(filepath.Join(other, "grouped"))
	c, _ := os.ReadFile(filepath.Join(other, "inline"))
	var minePids, otherPids []int
	for _, f := range strings.Fields(string(b)) {
		pid, _ := strconv.Atoi(f)
		minePids = append(minePids, pid)
	}
	for _, f := range strings.Fields(string(c)) {
		pid, _ := strconv.Atoi(f)
		otherPids = append(otherPids, pid)
	}
	_, left := reap(func() []int { return ProcessesUnder(mine) }, reapWithin)
	if len(left) != 0 || len(alive(minePids)) != 0 {
		t.Fatalf("the stub naming %s survives: %v", mine, alive(minePids))
	}
	if len(alive(otherPids)) != len(otherPids) {
		t.Fatalf("a stub not naming %s was stopped: %v of %v", mine, alive(otherPids), otherPids)
	}
}

func TestARunThatIsToBeKilled(t *testing.T) {
	if !ToBeKilled() {
		return
	}
	dir := t.TempDir()
	startStub(t, dir, filepath.Join(dir, "pids"), true)
	pids, err := os.ReadFile(filepath.Join(dir, "pids"))
	if err != nil {
		t.Fatal(err)
	}
	Started(t, string(pids))
}

func TestARunThatEndsOrIsKilledLeavesNoFolder(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]func(t *testing.T, run *exec.Cmd) (pids string){
		"ends": func(t *testing.T, run *exec.Cmd) string {
			out := t.TempDir()
			run.Args = append(run.Args, "-test.run=^TestReapHelper$")
			run.Env = append(run.Env, helperMode+"=leak", helperOut+"="+out)
			if said, err := run.CombinedOutput(); err == nil || !strings.Contains(string(said), Leftovers) {
				t.Fatalf("the run left nothing: %v\n%s", err, said)
			}
			return strings.Trim(fmt.Sprint(stubPids(t, out)), "[]")
		},
		"is killed": func(t *testing.T, run *exec.Cmd) string {
			run.Args = append(run.Args, "-test.run=^TestARunThatIsToBeKilled$")
			return Killed(t, run, syscall.SIGKILL)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			run := exec.Command(os.Args[0], "-test.count=1")
			run.Env = append(os.Environ(), "TMPDIR="+dir, "GOTMPDIR="+dir)
			var pids []int
			for _, f := range strings.Fields(ends(t, run)) {
				pid, err := strconv.Atoi(f)
				if err != nil {
					t.Fatal(err)
				}
				pids = append(pids, pid)
			}
			if len(pids) == 0 {
				t.Fatal("the run started nothing")
			}
			var left []string
			Until(t, 50*time.Millisecond, "the programs and the folders of the run are gone", func() bool {
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				left = nil
				for _, e := range entries {
					left = append(left, e.Name())
				}
				return len(left) == 0 && len(alive(pids)) == 0
			}, func() string { return fmt.Sprintf("the folder holds %v, and %v run", left, alive(pids)) })
		})
	}
}
