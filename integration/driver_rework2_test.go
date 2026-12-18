package integration

import (
	"context"
	"encoding/json"
	"fmt"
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

// S10 rework round 2: each of the review's must-fix items through the
// fixture's real Git, policy, fake agent and fake reviewer.

// sweepUntil sweeps every 100ms until cond holds for the ledger.
func (p *inProcess) sweepUntil(t *testing.T, ctx context.Context, what string, timeout time.Duration, cond func(*factory.State) bool) *factory.State {
	t.Helper()
	// The interval of a poll on cond: a sweep does real Git work, so it is
	// not spun faster than serve's own cadence.
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		s, err := p.f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if cond(s) {
			return s
		}
	}
	t.Fatalf("timed out waiting for %s\n%s", what, p.log.String())
	return nil
}

// toCode moves the fixture's new stories from backlog to code without
// dispatching them (no harness is installed for this sweep).
func (x *driverFixture) toCode(t *testing.T) {
	t.Helper()
	p := x.inProcess(t, nil)
	p.d.Installed = func([]string) bool { return false }
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.d.Wait()
}

// killAll kills the processes whose pids a fake session wrote to path.
func killAll(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	kill := fixtureCommand(t, "kill", append([]string{"-9"}, strings.Fields(string(b))...)...)
	t.Cleanup(func() { _ = kill.Run() })
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func agentProcesses(agentDir string) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !running(pid) {
			continue
		}
		env, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
		cmdline, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if slices.Contains(strings.Split(string(env), "\x00"), "FAKE_AGENT_DIR="+agentDir) || slices.Contains(strings.Split(string(cmdline), "\x00"), filepath.Join(agentDir, "agent.sh")) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (x *driverFixture) endsEveryAgentProcess(t *testing.T) {
	t.Helper()
	settled := func(within time.Duration, each func(int)) []int {
		for deadline := time.Now().Add(within); ; time.Sleep(50 * time.Millisecond) {
			left := agentProcesses(x.agentDir)
			if len(left) == 0 || time.Now().After(deadline) {
				return left
			}
			for _, pid := range left {
				each(pid)
			}
		}
	}
	t.Cleanup(func() {
		left := settled(2*time.Second, func(int) {})
		if len(left) == 0 {
			return
		}
		t.Errorf("AC3: processes the test started outlived it: %v", left)
		if still := settled(10*time.Second, func(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }); len(still) != 0 {
			t.Errorf("AC3: processes the test started cannot be ended: %v", still)
		}
	})
}

// seqOf is the sequence of the first event of id matching op and match.
func seqOf(s *factory.State, id, op string, match func(factory.Event) bool) uint64 {
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op && (match == nil || match(e)) {
			return e.Sequence
		}
	}
	return 0
}

func stoppedRun(epoch uint64) func(factory.Event) bool {
	return func(e factory.Event) bool {
		return e.Epoch == epoch && strings.Contains(e.Evidence, `"state":"stopped"`)
	}
}

func reviewCalls(x *driverFixture, id string) []string {
	b, _ := os.ReadFile(filepath.Join(x.agentDir, "reviews-"+id))
	return strings.Fields(strings.ReplaceAll(string(b), "\n", " "))
}

// Item 1: an agent that stays alive after satelle done does not hold back
// its gates, and its tree is reused for rework only once it is confirmed
// stopped (it is stopped: the story has moved on), for both launchers.
func TestALingeringSessionBlocksOnlyTheReuseOfItsTree(t *testing.T) {
	t.Parallel()
	for _, manager := range []bool{false, true} {
		t.Run(map[bool]string{false: "headless", true: "manager"}[manager], func(t *testing.T) {
			x := driverRepo(t, manager)
			x.setParallel(t, 1) // round 3: the lingering session holds the only slot
			id := x.story(t, "lingers", "linger-broken")
			p := x.inProcess(t, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer func() { cancel(); p.d.Wait() }()
			watched := filepath.Join(x.agentDir, "watched-"+id+"-2")
			s := p.sweepUntil(t, ctx, "the rework session", 60*time.Second, func(*factory.State) bool { return exists(watched) })
			pidOf(t, filepath.Join(x.agentDir, "pid-"+id+"-1"))
			returned := seqOf(s, id, factory.OpReturn, nil)
			stopped := seqOf(s, id, factory.OpRunState, stoppedRun(1))
			if returned == 0 || stopped == 0 || returned > stopped {
				t.Fatalf("the gates waited for the session (return %d, stopped %d)\n%s", returned, stopped, p.log.String())
			}
			if claim2 := seqOf(s, id, "claim", func(e factory.Event) bool { return strings.Contains(e.Evidence, `"epoch":2`) }); claim2 < stopped {
				t.Fatalf("epoch 2 claimed (%d) before epoch 1 stopped (%d)", claim2, stopped)
			}
			if b, _ := os.ReadFile(watched); strings.TrimSpace(string(b)) != "dead" {
				t.Fatalf("the rework session started beside the lingering one (%s)\n%s", b, p.log.String())
			}
			if s.Items[id].Rejections["unit"] != 1 {
				t.Fatalf("rejections %v", s.Items[id].Rejections)
			}
			// The rework session finishes before the fixture is removed.
			p.sweepUntil(t, ctx, "the rework session's end", 60*time.Second, func(s *factory.State) bool {
				r := s.Items[id].Run
				return r != nil && r.Epoch == 2 && r.State == factory.RunStopped
			})
		})
	}
}

// Item 2: a restarted driver stops the whole session, a worker that
// ignores TERM included, before the tree is reused.
func TestARestartedDriverStopsASurvivingWorker(t *testing.T) {
	t.Parallel()
	var agentDir string
	t.Cleanup(func() {
		if left := agentProcesses(agentDir); agentDir != "" && len(left) != 0 {
			t.Errorf("AC2: agent.sh processes the test started still run: %v", left)
		}
	})
	x := driverRepo(t, false)
	agentDir = x.agentDir
	x.endsEveryAgentProcess(t)
	id := x.story(t, "has a worker", "worker")
	first := x.inProcess(t, nil)
	ctx1, stop := context.WithCancel(context.Background())
	pids := filepath.Join(x.agentDir, "pid-"+id+"-1")
	first.sweepUntil(t, ctx1, "the first session", 10*time.Second, func(*factory.State) bool { return exists(pids) })
	stop()
	first.d.Wait()
	b, _ := os.ReadFile(pids)
	var leader, worker int
	fmt.Sscan(string(b), &leader, &worker)
	kill := fixtureCommand(t, "kill", "-9", fmt.Sprint(leader), fmt.Sprint(worker))
	t.Cleanup(func() { _ = kill.Run() })
	second := x.inProcess(t, nil)
	second.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx2, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); second.d.Wait() }()
	if err := second.d.Sweep(ctx2); err != nil {
		t.Fatal(err)
	}
	if running(leader) || running(worker) {
		t.Fatalf("the session survives (leader %v, worker %v)\n%s", running(leader), running(worker), second.log.String())
	}
	s, _ := second.f.Snapshot()
	if got := lapsesOf(s, id); !slices.Equal(got, []uint64{1}) || claimsOf(s, id) != 2 {
		t.Fatalf("lapses %v, claims %d\n%s", got, claimsOf(s, id), second.log.String())
	}
	watched := filepath.Join(x.agentDir, "watched-"+id+"-2")
	waitFor(t, "the second session", second.log.String, func() bool { return exists(watched) })
	if b, _ := os.ReadFile(watched); strings.TrimSpace(string(b)) != "dead" {
		t.Fatalf("the second session started beside the worker (%s)", b)
	}
	// The fake agent writes its watched file before its pid file.
	pid2 := filepath.Join(x.agentDir, "pid-"+id+"-2")
	waitFor(t, "the second session's pid", second.log.String, func() bool { return exists(pid2) })
	killAll(t, pid2)
}

// Items 2 and 3: a session recorded as starting whose group was never
// registered is unknown while the driver that started it still runs (and
// gone once it does not). While it is unknown, after its lease lapsed,
// neither an operator's open, nor a competing sweep, nor a direct claim
// reuses the tree: one lapse, no new writer.
func TestAnUnknownSessionFencesOpenAndCompetingSweeps(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	unknownID := x.story(t, "registration lost", "")
	goneID := x.story(t, "driver gone", "hang")
	x.toCode(t)
	p := x.inProcess(t, nil)
	dead := fixtureCommand(t, "true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	for id, driver := range map[string]string{
		unknownID: fmt.Sprintf("%s:%d:other", host, os.Getpid()),
		goneID:    fmt.Sprintf("%s:%d:other", host, dead.Process.Pid),
	} {
		c, err := p.f.Claim("claude", factory.Claim{Item: id})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.f.RecordLaunch(id, c.Lease.Epoch, factory.Run{Session: id + "-1", Launcher: "headless", Driver: driver}, map[string]string{"session": id + "-1"}); err != nil {
			t.Fatal(err)
		}
	}
	restarted := x.inProcess(t, nil)
	restarted.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); restarted.d.Wait() }()
	if err := restarted.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := restarted.f.Snapshot()
	// Round 3: a start that may still be in flight stays starting (it is
	// never recorded unknown, so no later probe can call it stopped).
	if it := s.Items[unknownID]; it.Run == nil || it.Run.State != factory.RunStarting || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "may still be starting") {
		t.Fatalf("unregistered with a live driver: %+v %+v\n%s", it.Run, it.CheckWait, restarted.log.String())
	}
	if it := s.Items[goneID]; seqOf(s, goneID, factory.OpRunState, stoppedRun(1)) == 0 || claimsOf(s, goneID) != 2 {
		t.Fatalf("unregistered with its driver gone was not dispatched: %+v\n%s", it.Run, restarted.log.String())
	}
	gonePid := filepath.Join(x.agentDir, "pid-"+goneID+"-2")
	waitFor(t, "the redispatched session's pid", restarted.log.String, func() bool { return exists(gonePid) })
	killAll(t, gonePid)
	if out := x.c.expect(2, x.repo, "open", unknownID, "--no-launch"); !strings.Contains(out, "confirmed stopped") {
		t.Fatalf("open: %s", out)
	}
	competing := x.inProcess(t, nil)
	competing.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	if err := competing.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := competing.f.Claim("claude", factory.Claim{Item: unknownID}); err == nil {
		t.Fatal("a stale claim reused the tree")
	}
	s, _ = restarted.f.Snapshot()
	if got := lapsesOf(s, unknownID); !slices.Equal(got, []uint64{1}) || claimsOf(s, unknownID) != 1 || exists(filepath.Join(x.agentDir, "writers-"+unknownID)) {
		t.Fatalf("lapses %v, claims %d", got, claimsOf(s, unknownID))
	}
}

// Item 5: when both enforced reviewers reject, the station settles once
// with both findings, and the rework prompt carries both.
func TestEveryEnforcedRejectionReachesTheRework(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1) // the fake reviewer answers by launch order: one gate at a time
	id := x.story(t, "two reviewers object", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "reject-both-once")
	s, log := x.until(t, 12, func(s *factory.State) bool { return s.Items[id].Done }, "--tick", "100ms")
	type ret struct {
		Failed []struct {
			Gate     string
			Findings []factory.Finding
		}
		Findings []factory.Finding
	}
	returns := evidenceOf[ret](t, s, factory.OpReturn, id)
	if len(returns) != 1 || len(returns[0].Failed) != 2 || returns[0].Failed[0].Gate != "review" || returns[0].Failed[1].Gate != "approve" || len(returns[0].Findings) != 2 {
		t.Fatalf("returns: %+v\n%s", returns, log)
	}
	if r := s.Items[id].Rejections["approval"]; r != 1 {
		t.Fatalf("rounds spent: %d", r)
	}
	rework := x.prompt(t, id, 2)
	for _, want := range []string{"review: acceptance-unmet", "approve: free-holder-shown"} {
		if !strings.Contains(rework, want) {
			t.Fatalf("the rework prompt lacks %q:\n%s", want, rework)
		}
	}
}

// Item 6: review passes while approval waits; on the retry the review's
// vote is reused and no second verdict is recorded for it.
func TestAReusedVoteRecordsNoSecondVerdict(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1) // the fake reviewer answers by launch order: one gate at a time
	id := x.story(t, "approval waits once", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "pass-wait-once")
	s, log := x.until(t, 12, func(s *factory.State) bool { return s.Items[id].Done }, "--tick", "100ms")
	if calls := reviewCalls(x, id); len(calls) != 6 { // three launches, two fields each
		t.Fatalf("reviewer launches: %v\n%s", calls, log)
	}
	verdicts := map[string]int{}
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpGateResult && e.Station == "approval" {
			var r factory.CheckResult
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				t.Fatal(err)
			}
			verdicts[r.Gate+"="+r.Result]++
		}
	}
	if verdicts["review=pass"] != 1 || verdicts["approve=pass"] != 1 || verdicts["approve=wait"] != 1 {
		t.Fatalf("verdicts: %v", verdicts)
	}
}

// Item 7: an enforced judge wait whose reviewer is cooling down until a
// distant reset is revisited at the wait's bound and held, with no
// reviewer launched and no round spent.
func TestAJudgeWaitIsHeldAtItsBound(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "quota forever", "")
	x.until(t, 6, atJudge(id))
	calls := len(reviewCalls(x, id))
	p := x.inProcess(t, nil)
	p.d.Judge = nil // the built-in judge runner
	p.skew.Store(int64(factory.WaitBound + time.Hour))
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.d.Wait()
	it := snapshotOf(t, x.project).Items[id]
	if it.Hold == nil || it.Hold.Obligation != "review,approve" || !strings.Contains(it.Hold.Evidence, "infrastructure") || it.Rejections["approval"] != 0 {
		t.Fatalf("not held at the bound: %+v %v\n%s", it.Hold, it.Rejections, p.log.String())
	}
	if n := len(reviewCalls(x, id)); n != calls {
		t.Fatalf("a cooling reviewer was launched (%d calls, was %d)", n, calls)
	}
}

// Item 8: an expired interactive lease does not strand its story: once its
// tree is clean at the recorded tip the driver dispatches it; until then it
// waits.
func TestAnExpiredInteractiveLeaseIsDispatchedOnceItsTreeIsSafe(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "left open", "")
	x.toCode(t)
	p := x.inProcess(t, nil)
	x.c.expect(0, x.repo, "open", id, "--no-launch")
	stray := filepath.Join(x.wtRoot, id, "stray.txt")
	writeFile(t, stray, "left behind\n")
	p.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := p.f.Snapshot()
	if it := s.Items[id]; claimsOf(s, id) != 1 || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "uncommitted") {
		t.Fatalf("a dirty tree was reused: %+v\n%s", it.CheckWait, p.log.String())
	}
	os.Remove(stray)
	p.sweepUntil(t, ctx, "the dispatch", 20*time.Second, func(s *factory.State) bool {
		_, ok := s.PresentedRevision(id)
		return ok || s.Items[id].Station == "unit" || s.Items[id].Station == "approval"
	})
	s, _ = p.f.Snapshot()
	if claimsOf(s, id) != 2 || len(lapsesOf(s, id)) != 0 {
		t.Fatalf("claims %d lapses %v", claimsOf(s, id), lapsesOf(s, id))
	}
}

// Follow-up: at a presented mixed station a failing enforce check returns
// the story even though the observe judge beside it passes.
func TestServeEnforcesAFailingCheckBesideAPassingObserveJudge(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.reapply(t, func(wf string) string {
		return strings.Replace(wf, `gates = ["review", "approve"]`, `gates = ["strict", "glance"]`, 1)
	})
	id := x.story(t, "mixed", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	s, log := x.until(t, 8, func(s *factory.State) bool {
		return len(evidenceOf[struct{ From string }](t, s, factory.OpReturn, id)) > 0
	}, "--tick", "100ms")
	type ret struct {
		From, To string
		Failed   []struct{ Gate string }
	}
	r := evidenceOf[ret](t, s, factory.OpReturn, id)[0]
	if r.From != "approval" || r.To != "code" || len(r.Failed) != 1 || r.Failed[0].Gate != "strict" {
		t.Fatalf("return: %+v\n%s", r, log)
	}
	glanced := false
	for _, res := range evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id) {
		glanced = glanced || res.Gate == "glance" && res.Result == "pass"
	}
	if !glanced {
		t.Fatal("the observe judge did not pass")
	}
}
