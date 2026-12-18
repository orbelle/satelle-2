package integration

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

	"github.com/orbelle/satelle/v2/factory"
)

const leavesSleeps = `sleep 600 > /dev/null 2>&1 &
grouped=$!
own=$(bash -c 'set -m; sleep 600 > /dev/null 2>&1 & echo $!')
echo "$grouped $own" > bg.tmp && mv bg.tmp bg
while [ ! -e go ]; do sleep 0.05; done`

type leftAgent struct {
	leader int
	bg     []int
	dir    string
	exited <-chan struct{}
}

func startLeftAgent(t *testing.T) leftAgent {
	t.Helper()
	dir := t.TempDir()
	cmd := fixtureCommand(t, "sh", "-c", leavesSleeps)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	a := leftAgent{leader: cmd.Process.Pid, dir: dir, exited: exited}
	t.Cleanup(func() {
		_ = syscall.Kill(-a.leader, syscall.SIGKILL)
		for _, pid := range a.bg {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	within(t, 30*time.Second, "the agent's background sleeps", func() string { return "" }, func() bool {
		_, err := os.Stat(filepath.Join(dir, "bg"))
		return err == nil
	})
	b, err := os.ReadFile(filepath.Join(dir, "bg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		a.bg = append(a.bg, pid)
	}
	if len(a.bg) != 2 || !running(a.bg[0]) || !running(a.bg[1]) {
		t.Fatalf("background sleeps %v", a.bg)
	}
	return a
}

func (a leftAgent) exit(t *testing.T) {
	t.Helper()
	writeFile(t, filepath.Join(a.dir, "go"), "")
	if !endedWithin(a.exited, 10*time.Second) {
		t.Fatalf("the agent %d did not exit", a.leader)
	}
}

func endedSleeps(t *testing.T, s *factory.State, id string) bool {
	t.Helper()
	for _, r := range evidenceOf[reapedRun](t, s, factory.OpRunState, id) {
		if r.State == factory.RunStopped && r.Ended != nil && r.Ended.Count == 2 &&
			slices.Equal(r.Ended.Commands, []string{"sleep", "sleep"}) {
			return true
		}
	}
	return false
}

func TestAC1AC2AnAdoptedSessionWhoseAgentExitsHasTheProcessesItLeftEndedAndNamed(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	p, _ := x.adopter(t)
	p.d.Tick = 200 * time.Millisecond
	ids := x.atCode(t, p, "", "adopted, then leaves sleeps", "left sleeps while no serve ran")
	adopted, died := ids[0], ids[1]
	live, dead := startLeftAgent(t), startLeftAgent(t)
	leaveSession(t, p.f, adopted, factory.Run{Group: live.leader, Dir: x.repo, Driver: goneDriver(t)})
	leaveSession(t, p.f, died, factory.Run{Group: dead.leader, Dir: x.repo, Driver: goneDriver(t)})
	dead.exit(t)
	if !running(dead.bg[0]) || !running(dead.bg[1]) {
		t.Fatalf("the sleeps of %s ended with its agent", died)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); p.d.Wait() }()
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := p.d.Supervised(); !slices.Equal(got, []string{adopted}) {
		t.Fatalf("supervised %v, want only %s\n%s", got, adopted, p.log.String())
	}
	s, _ := p.f.Snapshot()
	if running(dead.bg[0]) || running(dead.bg[1]) || !endedSleeps(t, s, died) {
		t.Fatalf("AC1, AC2: the sleeps %s left while no serve ran: running %v %v, run %+v\n%s", died,
			running(dead.bg[0]), running(dead.bg[1]), s.Items[died].Run, p.log.String())
	}
	if c := lapseCauses(t, s, died); !slices.Equal(c, []string{factory.LapseEnded}) {
		t.Fatalf("%s: lapses %v\n%s", died, c, p.log.String())
	}
	if !running(live.bg[0]) || !running(live.bg[1]) || s.Items[adopted].Run.State != factory.RunLive {
		t.Fatalf("the adopted session %s was ended while its agent ran: %+v\n%s", adopted, s.Items[adopted].Run, p.log.String())
	}

	live.exit(t)
	within(t, 6*time.Second+2*p.d.Tick, "AC1: the adopted session's sleeps to end", p.log.String, func() bool {
		return !running(live.bg[0]) && !running(live.bg[1])
	})
	within(t, 10*time.Second, "AC2: the adopted session's end event", p.log.String, func() bool {
		s, _ := p.f.Snapshot()
		return endedSleeps(t, s, adopted) && len(lapsesOf(s, adopted)) == 1
	})
	if !strings.Contains(p.log.String(), adopted+": session "+adopted+"-1 left 2 processes running; ended them: sleep, sleep") {
		t.Fatalf("AC2: the log does not report what the adopted session left\n%s", p.log.String())
	}
}
