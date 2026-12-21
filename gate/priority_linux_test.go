package gate

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/factory"
)

// niceOf is the nice value field of a /proc/<pid>/stat line.
func niceOf(t *testing.T, stat string) int {
	t.Helper()
	_, after, ok := strings.Cut(stat, ") ")
	fields := strings.Fields(after)
	if !ok || len(fields) < 17 {
		t.Fatalf("unreadable stat %q", stat)
	}
	n, err := strconv.Atoi(fields[16])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAC1AGateCommandAndItsChildrenRunAtNiceTenWhileServeKeepsItsOwnPriority(t *testing.T) {
	ownNice, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	ownIO, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, 1, 0, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	// A serve already below the gate's priority keeps its children there.
	want := max(20-ownNice, GateNice)
	dir := t.TempDir()
	out := filepath.Join(dir, "child")
	// The shell's child reads its own nice; the shell sleeps first so the
	// group is lowered before it starts anything, as it is in practice.
	c := check{command: "sleep 0.2; cat /proc/self/stat > " + out + "; sleep 0.3", timeout: 10e9}
	r := factory.CheckResult{Gate: "unit", Result: "pass"}
	c.runCommand(t.Context(), dir, "", nil, &r, nil)
	if r.Result != "pass" {
		t.Fatalf("AC1: the check did not pass: %+v", r)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := niceOf(t, string(b)); got != want {
		t.Fatalf("AC1: the gate's child runs at nice %d, want %d", got, want)
	}
	if now, _ := unix.Getpriority(unix.PRIO_PROCESS, 0); now != ownNice {
		t.Fatalf("AC1: serve's priority changed from %d to %d", ownNice, now)
	}
	if now, _, _ := unix.Syscall(unix.SYS_IOPRIO_GET, 1, 0, 0); now != ownIO {
		t.Fatalf("AC1: serve's IO priority changed from %#x to %#x", ownIO, now)
	}
}

func TestAC1AStartedGateGroupIsAtTheLowestBestEffortIOLevel(t *testing.T) {
	own, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := max(20-own, GateNice)
	cmd := Command(t.Context(), t.TempDir(), "sleep", "5")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer func() { Finish(cmd); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	prio, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, 1, uintptr(pid), 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	if class, level := prio>>ioprioClassShift, prio&(1<<ioprioClassShift-1); class != ioprioClassBestEffort || level != ioprioBestEffortLowest {
		t.Fatalf("AC1: the gate process is at IO class %d level %d, want best-effort (%d) level %d", class, level, ioprioClassBestEffort, ioprioBestEffortLowest)
	}
	nice, err := syscall.Getpriority(syscall.PRIO_PROCESS, pid)
	if err != nil {
		t.Fatal(err)
	}
	if 20-nice != want {
		t.Fatalf("AC1: the gate process runs at nice %d, want %d", 20-nice, want)
	}
}
