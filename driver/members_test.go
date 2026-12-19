package driver

import (
	"context"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func procStat(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil
	}
	s := string(b)
	return strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
}

func alive(pid int) bool {
	f := procStat(pid)
	return len(f) > 0 && f[0] != "Z" && f[0] != "X"
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	var pid int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(path)
		if n, perr := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && perr == nil {
			pid = n
			break
		}
	}
	if pid == 0 {
		t.Fatalf("no pid in %s", path)
	}
	return pid
}

func TestAC1AnAdoptedSessionIsReadEndedOnceItsAgentExitsThoughItsLeftoversRun(t *testing.T) {
	dir := testutil.TempDir(t)
	var group int
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "sleep 600 > /dev/null 2>&1 & echo $! > bg.tmp && mv bg.tmp bg"}},
		dir, nil, os.Stderr, func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	bg := readPid(t, filepath.Join(dir, "bg"))
	adopted := &process{group: group, adopted: true}
	<-p.exited
	if st := adopted.state(context.Background()); st != absent {
		t.Fatalf("AC1: an adopted session whose agent exited is %v", st)
	}
	if groupState(group) != live || sessionState(group) != live || !alive(bg) {
		t.Fatalf("AC1: the leftover sleep %d is not in the session %d", bg, group)
	}
	if st, ended := reapSession(context.Background(), group); st != absent || alive(bg) || !slices.Equal(ended, []string{"sleep"}) {
		t.Fatalf("AC1: %v, ended %v", st, ended)
	}
}

func TestAC1AnAdoptedSessionIsLiveWhileItsAgentRuns(t *testing.T) {
	dir := testutil.TempDir(t)
	var group int
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "while [ ! -e go ]; do sleep 0.05; done"}},
		dir, nil, os.Stderr, func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-group, syscall.SIGKILL); <-p.exited })
	if st := (&process{group: group, adopted: true}).state(context.Background()); st != live {
		t.Fatalf("AC1: an adopted session whose agent runs is %v", st)
	}
	if leaderState(0) != unknown {
		t.Fatal("AC1: a session with no group is known")
	}
}
