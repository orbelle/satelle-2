package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

// S10 rework round 3: the review's four must-fix items and the owned-
// session hardening, through the fixture.

// Item 1: a restarted driver probes a manager-held session where it was
// launched: the probe reads a marker relative to the session's worktree,
// so probing from the control checkout would call a live writer gone.
func TestARestartedDriverProbesAManagerSessionWhereItRuns(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	id := x.story(t, "survives a restart under the manager", "hang")
	first := x.inProcess(t, nil)
	ctx1, stop := context.WithCancel(context.Background())
	pidFile := filepath.Join(x.agentDir, "pid-"+id+"-1")
	first.sweepUntil(t, ctx1, "the first session", 20*time.Second, func(*factory.State) bool { return exists(pidFile) })
	pid := pidOf(t, pidFile)
	stop()
	first.d.Wait()
	second := x.inProcess(t, nil)
	second.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx2, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); second.d.Wait() }()
	if err := second.d.Sweep(ctx2); err != nil {
		t.Fatal(err)
	}
	if running(pid) {
		t.Fatalf("the manager's session still runs\n%s", second.log.String())
	}
	s, _ := second.f.Snapshot()
	if got := lapsesOf(s, id); !slices.Equal(got, []uint64{1}) || claimsOf(s, id) != 2 {
		t.Fatalf("lapses %v, claims %d\n%s", got, claimsOf(s, id), second.log.String())
	}
	if !strings.Contains(stateWhy(s, id, 1), "runs without a lease") {
		t.Fatalf("the old session was not found running: %q\n%s", stateWhy(s, id, 1), second.log.String())
	}
	watched := filepath.Join(x.agentDir, "watched-"+id+"-2")
	waitFor(t, "the second session", second.log.String, func() bool { return exists(watched) })
	if b, _ := os.ReadFile(watched); strings.TrimSpace(string(b)) != "dead" {
		t.Fatalf("the second session started beside the first (%s)", b)
	}
	next := filepath.Join(x.agentDir, "pid-"+id+"-2")
	waitFor(t, "the second session's pid", second.log.String, func() bool { return exists(next) })
	pidOf(t, next)
}

// stateWhy joins the reasons recorded for epoch's session states.
func stateWhy(s *factory.State, id string, epoch uint64) string {
	var why []string
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpRunState && e.Epoch == epoch {
			why = append(why, e.Evidence)
		}
	}
	return strings.Join(why, " ")
}

// Item 2: a driver blocked inside a manager's start (starting recorded,
// the session not yet created) cannot be overtaken: a competing sweep
// after the lease expired lapses it once but does not call the absent
// session stopped, and dispatches only after the first start has ended
// and its session was stopped.
func TestADetachedStartInFlightFencesItsReplacement(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	id := x.story(t, "slow manager", "hang")
	block := filepath.Join(x.agentDir, "manager-block")
	writeFile(t, block, "")
	a := x.inProcess(t, nil)
	ctxA, cancelA := context.WithCancel(context.Background())
	defer func() { cancelA(); a.d.Wait() }()
	a.sweepUntil(t, ctxA, "the start in flight", 20*time.Second, func(s *factory.State) bool {
		r := s.Items[id].Run
		return r != nil && r.State == factory.RunStarting
	})
	// The manager is inside its start, blocked on manager-block.
	waitFor(t, "the manager's start", a.log.String, func() bool { return exists(filepath.Join(x.agentDir, "manager-entered")) })
	b := x.inProcess(t, nil)
	b.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctxB, cancelB := context.WithCancel(context.Background())
	defer func() { cancelB(); b.d.Wait() }()
	for range 3 {
		if err := b.d.Sweep(ctxB); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := b.f.Snapshot()
	it := s.Items[id]
	if claimsOf(s, id) != 1 || it.Run == nil || it.Run.State != factory.RunStarting || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "may still be starting") {
		t.Fatalf("a start in flight was overtaken: claims %d, run %+v, wait %+v\n%s", claimsOf(s, id), it.Run, it.CheckWait, b.log.String())
	}
	if got := lapsesOf(s, id); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("lapses %v", got)
	}
	os.Remove(block)
	pidFile := filepath.Join(x.agentDir, "pid-"+id+"-1")
	stoppedFirst := func() bool {
		return strings.Contains(a.log.String(), "stopped session "+id+"-1 (absent)")
	}
	waitFor(t, "the first session, or its stop", a.log.String, func() bool { return exists(pidFile) || stoppedFirst() })
	b.sweepUntil(t, ctxB, "the second dispatch", 30*time.Second, func(s *factory.State) bool { return claimsOf(s, id) == 2 })
	if exists(pidFile) && running(pidOf(t, pidFile)) {
		t.Fatal("the first session runs beside the second dispatch")
	}
	pastItsWatch := filepath.Join(x.agentDir, "prompt-"+id+"-2.txt")
	waitFor(t, "the second session", b.log.String, func() bool { return exists(pastItsWatch) })
	for _, line := range x.writers(t, id) {
		var item string
		var epoch, pid int
		if n, _ := fmt.Sscan(line, &item, &epoch, &pid); n == 3 && epoch == 1 && running(pid) {
			t.Fatalf("two writers: the first session (pid %d) runs beside the second\n%s", pid, a.log.String())
		}
	}
	if exists(pidFile) {
		watched := filepath.Join(x.agentDir, "watched-"+id+"-2")
		if out, _ := os.ReadFile(watched); strings.TrimSpace(string(out)) != "dead" {
			t.Fatalf("two writers (%s)", out)
		}
	}
	next := filepath.Join(x.agentDir, "pid-"+id+"-2")
	waitFor(t, "the second session's pid", b.log.String, func() bool { return exists(next) })
	pidOf(t, next)
}

// fakeHarness is an operator's harness under satelle open: it records its
// pid, idles until resume exists, then writes into the tree, and ends when
// end exists.
const fakeHarness = `#!/bin/sh
dir=$1
echo $$ > "$dir/harness-pid"
while [ ! -f "$dir/resume" ]; do sleep 0.05; done
echo late > late.txt
touch "$dir/wrote"
while [ ! -f "$dir/end" ]; do sleep 0.05; done
`

// Item 3: satelle open records the harness it launches; when its
// supervisor dies and the lease expires while the harness idles, the
// driver does not reuse the tree (clean and at the tip as it is) and
// waits until the harness ends; what the harness wrote meanwhile is then
// found and waited on as well.
func TestALaunchedInteractiveSessionFencesTheDriver(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "steered by a person", "")
	x.toCode(t)
	harness := filepath.Join(x.agentDir, "harness.sh")
	writeFile(t, harness, fakeHarness)
	if err := os.Chmod(harness, 0o755); err != nil {
		t.Fatal(err)
	}
	open := exec.Command(x.c.bin, "open", id, "--", harness, x.agentDir)
	open.Dir, open.Env = x.repo, commandEnv(t, x.c.env...)
	if err := open.Start(); err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(x.agentDir, "harness-pid")
	waitFor(t, "the harness", func() string { return "" }, func() bool { return exists(pidFile) })
	hpid := pidOf(t, pidFile)
	_ = open.Process.Kill() // the supervisor dies; the harness lives on
	_ = open.Wait()
	if !running(hpid) {
		t.Fatal("the harness died with its supervisor")
	}
	p := x.inProcess(t, nil)
	p.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := p.f.Snapshot()
	it := s.Items[id]
	if claimsOf(s, id) != 1 || it.Run == nil || !it.Run.Interactive || it.Run.Pid != hpid || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "interactive session") {
		t.Fatalf("an idle harness's tree was reused: claims %d, run %+v, wait %+v\n%s", claimsOf(s, id), it.Run, it.CheckWait, p.log.String())
	}
	if _, err := p.f.Claim("bob", factory.Claim{Item: id, Interactive: true}); err == nil {
		t.Fatal("an operator reopened the tree under a live harness")
	}
	writeFile(t, filepath.Join(x.agentDir, "resume"), "")
	waitFor(t, "the late write", p.log.String, func() bool { return exists(filepath.Join(x.agentDir, "wrote")) })
	writeFile(t, filepath.Join(x.agentDir, "end"), "")
	waitFor(t, "the harness's end", p.log.String, func() bool { return !running(hpid) })
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ = p.f.Snapshot()
	it = s.Items[id]
	if claimsOf(s, id) != 1 || it.Run.State != factory.RunStopped || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "uncommitted") {
		t.Fatalf("after the harness ended: claims %d, run %+v, wait %+v\n%s", claimsOf(s, id), it.Run, it.CheckWait, p.log.String())
	}
}

// Item 4: with one slot, a performer that stays alive after satelle done
// yields its slot to the review its presentation needs: it is stopped
// before the reviewer is launched, for both launchers.
func TestALingeringPerformerYieldsItsSlotToTheReview(t *testing.T) {
	t.Parallel()
	for _, manager := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "manager"}[manager], func(t *testing.T) {
			x := driverRepo(t, manager)
			x.setParallel(t, 1)
			id := x.story(t, "lingers into review", "linger")
			writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
			p := x.inProcess(t, nil)
			p.d.Judge = nil
			ctx, cancel := context.WithCancel(context.Background())
			defer func() { cancel(); p.d.Wait() }()
			s := p.sweepUntil(t, ctx, "done", 60*time.Second, func(s *factory.State) bool { return s.Items[id].Done })
			pidOf(t, filepath.Join(x.agentDir, "pid-"+id+"-1"))
			stopped := seqOf(s, id, factory.OpRunState, stoppedRun(1))
			review := seqOf(s, id, factory.OpGateResult, func(e factory.Event) bool { return e.Station == "approval" })
			if stopped == 0 || review == 0 || stopped > review {
				t.Fatalf("the review ran beside the performer (stopped %d, review %d)\n%s", stopped, review, p.log.String())
			}
		})
	}
}

// Hardening: a manager that acknowledges its start late while its agent
// presents and is returned at once; the sweep reads the driver's owned
// session while the start is still being published (run under -race).
func TestAFastAgentUnderASlowManagerAcknowledgement(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	hold := filepath.Join(x.agentDir, "manager-hold")
	writeFile(t, hold, "")
	id := x.story(t, "fast agent", "broken-once")
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	defer os.Remove(hold)
	startUnacknowledged := func(e factory.Event) bool { return strings.Contains(e.Evidence, "still being started") }
	s := p.sweepUntil(t, ctx, "the return while the start is unacknowledged", 120*time.Second, func(s *factory.State) bool {
		return seqOf(s, id, factory.OpDriverWait, startUnacknowledged) != 0
	})
	if claimsOf(s, id) != 1 || s.Items[id].Station != "code" {
		t.Fatalf("the story moved on before its start was acknowledged: %d claims, at %s\n%s", claimsOf(s, id), s.Items[id].Station, p.log.String())
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	p.sweepUntil(t, ctx, "the rework", 120*time.Second, func(s *factory.State) bool {
		return claimsOf(s, id) == 2 && s.Items[id].Station != "code"
	})
}
