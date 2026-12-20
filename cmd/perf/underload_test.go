package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const underLoadBound = 30 * time.Second

func underLoad(t *testing.T, stub string, env []string, args ...string) (string, error) {
	t.Helper()
	out, err, _ := underLoadMarked(t, stub, env, args...)
	return out, err
}

func underLoadMarked(t *testing.T, stub string, env []string, args ...string) (string, error, string) {
	t.Helper()
	script, err := filepath.Abs("../../scripts/perf-under-load.sh")
	if err != nil {
		t.Fatal(err)
	}
	perf := filepath.Join(t.TempDir(), "perf.sh")
	if err := os.WriteFile(perf, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	mark := underLoadMark(t)
	t.Cleanup(func() {
		for _, pid := range processesMarked(t, mark) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), underLoadBound)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", append([]string{script}, args...)...)
	cmd.Env = append(append(os.Environ(), "PERF_COMMAND="+perf, mark), env...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("perf-under-load did not finish within %s (err %v):\n%s", underLoadBound, err, out)
	}
	return string(out), err, mark
}

func underLoadMark(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "PERF_UNDER_LOAD_TEST_MARK=" + hex.EncodeToString(b)
}

func processesMarked(t *testing.T, mark string) []int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		environ, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
		if err != nil {
			continue
		}
		for _, v := range bytes.Split(environ, []byte{0}) {
			if string(v) == mark {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

func TestAC2PerfUnderLoadRunsThreeTimesBesideALoadOnHalfTheCoresWithinTenMinutes(t *testing.T) {
	out, err := underLoad(t, "echo \"stub perf $1\"\n", nil, "BASEREV")
	if err != nil {
		t.Fatalf("AC2: perf-under-load failed: %v\n%s", err, out)
	}
	load := max(runtime.NumCPU()/2, 1)
	want := "beside " + strconv.Itoa(load) + " CPU-bound processes on " + strconv.Itoa(runtime.NumCPU()) + " cores, within 600s"
	if !strings.Contains(out, want) {
		t.Errorf("AC2: the load is not half the cores within ten minutes, want %q:\n%s", want, out)
	}
	if n := strings.Count(out, "stub perf BASEREV"); n != 3 {
		t.Errorf("AC2: perf ran %d times against BASEREV, want 3:\n%s", n, out)
	}
	if !strings.Contains(out, "perf-under-load: 0 of 3 runs failed") {
		t.Errorf("AC2: the runs are not all reported passed:\n%s", out)
	}
}

func TestAC3PerfUnderLoadStopsARunThatOutlastsItsLimitAndFails(t *testing.T) {
	out, err := underLoad(t, "echo started\nexec sleep 600\n", []string{"PERF_UNDER_LOAD_SECONDS=1"}, "HEAD", "1")
	if err == nil {
		t.Fatalf("AC3: a run past its limit passed:\n%s", out)
	}
	for _, want := range []string{"within 1s", "run 1 of 1 failed or passed 1s", "1 of 1 runs failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: missing %q:\n%s", want, out)
		}
	}
}

func TestAC3PerfUnderLoadStartsNoRunOnceItsLimitHasPassed(t *testing.T) {
	out, err := underLoad(t, "echo ran\n", []string{"PERF_UNDER_LOAD_SECONDS=0"}, "HEAD", "2")
	if err == nil || strings.Contains(out, "ran\n") || !strings.Contains(out, "0s passed before run 1 of 2") || !strings.Contains(out, "2 of 2 runs failed") {
		t.Fatalf("AC1: a run started after the limit (err %v):\n%s", err, out)
	}
}

func TestAC2PerfUnderLoadWithALimitThatHasPassedLeavesNoProcessRunning(t *testing.T) {
	out, err, mark := underLoadMarked(t, "echo ran\n", []string{"PERF_UNDER_LOAD_SECONDS=0"}, "HEAD", "2")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || strings.Contains(out, "ran\n") {
		t.Fatalf("AC2: the script started a run or did not fail (err %v):\n%s", err, out)
	}
	if pids := processesMarked(t, mark); len(pids) != 0 {
		t.Fatalf("AC2: processes %v the script started are still running:\n%s", pids, out)
	}
}
