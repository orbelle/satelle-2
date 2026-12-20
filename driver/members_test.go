package driver

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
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

type stubbornSession struct {
	dir                      string
	group, grouped, stubborn int
}

func exitedStubbornSession(t *testing.T) stubbornSession {
	t.Helper()
	dir := testutil.TempDir(t)
	script := `sleep 600 > /dev/null 2>&1 & echo $! > grouped.tmp && mv grouped.tmp grouped
bash -c 'set -m; (trap "touch termed" TERM; while :; do sleep 0.1; done) > /dev/null 2>&1 & echo $!' > stubborn.tmp && mv stubborn.tmp stubborn`
	var group int
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", script}}, dir, nil, os.Stderr,
		func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	grouped, stubborn := readPid(t, filepath.Join(dir, "grouped")), readPid(t, filepath.Join(dir, "stubborn"))
	<-p.exited
	gs, ss := procStat(grouped), procStat(stubborn)
	if len(gs) < 4 || len(ss) < 4 || gs[2] != strconv.Itoa(group) || ss[2] == strconv.Itoa(group) || ss[3] != strconv.Itoa(group) {
		t.Fatalf("AC1: the session (group %d) left %v and %v", group, gs, ss)
	}
	return stubbornSession{dir: dir, group: group, grouped: grouped, stubborn: stubborn}
}

func (x stubbornSession) reaped(t *testing.T, st state, ended []string) {
	t.Helper()
	if st != absent || alive(x.grouped) || alive(x.stubborn) {
		t.Fatalf("AC1: after the reap the session is %v, sleep alive %v, stubborn alive %v", st, alive(x.grouped), alive(x.stubborn))
	}
	if _, err := os.Stat(filepath.Join(x.dir, "termed")); err != nil {
		t.Fatal("AC1: the stubborn process was not sent SIGTERM")
	}
	if !slices.Contains(ended, "sleep") || !slices.Contains(ended, "bash") {
		t.Fatalf("AC1: ended %v", ended)
	}
}

func TestAC1AnExitedSessionsLeftoversAreTermedThenKilledAfterFiveSeconds(t *testing.T) {
	x := exitedStubbornSession(t)
	st, ended := reapSession(context.Background(), x.group)
	x.reaped(t, st, ended)
}

func exitedHeedingSession(t *testing.T) (group, bg int) {
	t.Helper()
	dir := testutil.TempDir(t)
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "sleep 600 > /dev/null 2>&1 & echo $! > bg.tmp && mv bg.tmp bg"}},
		dir, nil, os.Stderr, func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	bg = readPid(t, filepath.Join(dir, "bg"))
	<-p.exited
	return group, bg
}

func TestAC1ASessionWhoseLeftoversHeedSIGTERMEndsWithoutTheGrace(t *testing.T) {
	group, bg := exitedHeedingSession(t)
	st, ended := reapSession(context.Background(), group)
	if st != absent || alive(bg) || !slices.Equal(ended, []string{"sleep"}) {
		t.Fatalf("AC1: %v, ended %v", st, ended)
	}
	if st, ended := reapSession(context.Background(), group); st != absent || ended != nil {
		t.Fatalf("AC1: a session with nothing left ended %v (%v)", ended, st)
	}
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
