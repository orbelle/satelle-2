package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// S10 rework round 1: the review's must-fix items, each through the
// fixture's real Git, policy and fake agent.

// writers lists the sessions that worked id, one line per session.
func (x *driverFixture) writers(t *testing.T, id string) []string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(x.agentDir, "writers-"+id))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// reapply edits the delivery workflow and applies it.
func (x *driverFixture) reapply(t *testing.T, edit func(string) string) {
	t.Helper()
	path := filepath.Join(x.project, "workflows", "delivery.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := edit(string(b))
	version := regexp.MustCompile(`(?m)^version = (\d+)$`)
	v, _ := strconv.Atoi(version.FindStringSubmatch(next)[1])
	next = version.ReplaceAllString(next, fmt.Sprintf("version = %d", v+1))
	writeFile(t, path, next)
	commit(t, x.repo, "policy change")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

// setParallel applies a driver concurrency limit of n (before any story is
// in flight).
func (x *driverFixture) setParallel(t *testing.T, n int) {
	t.Helper()
	path := filepath.Join(x.project, "satelle.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(b), "max_parallel = 2", fmt.Sprintf("max_parallel = %d", n), 1))
	commit(t, x.repo, "driver limit")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

const backlogLine = "backlog = { gates = [\"story-shape\"], next = \"code\" }"

// inProcess is a driver over the fixture's ledger whose clock the test
// moves (skew is added to the real clock).
type inProcess struct {
	d    *driver.Driver
	f    *factory.Factory
	skew atomic.Int64
	log  *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func (x *driverFixture) inProcess(t *testing.T, j driver.Judge) *inProcess {
	t.Helper()
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	p := &inProcess{f: f, log: &syncBuffer{}}
	f.Clock = func() time.Time { return time.Now().Add(time.Duration(p.skew.Load())) }
	if j == nil {
		j = driver.NotBuilt{}
	}
	// The driver takes its check and review slots in the test's own slot
	// directory, the one its satelle commands use: never in the process's,
	// which every parallel test's in-process driver would share.
	p.d = &driver.Driver{Factory: f, Control: x.repo, Judge: j, Bin: x.c.bin, Log: p.log, Tick: 50 * time.Millisecond, SlotDir: x.c.slots}
	return p
}

// waitFor polls cond for up to ten seconds.
func waitFor(t *testing.T, what string, log func() string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s\n%s", what, log())
}

// pidOf reads a fake session's pid; the test kills its group at the end.
func pidOf(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL); _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// running reports whether pid is a process that has not exited.
func running(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return syscall.Kill(pid, 0) == nil
	}
	fields := strings.Fields(string(b))
	return len(fields) > 2 && fields[2] != "Z"
}

func lapsesOf(s *factory.State, id string) []uint64 {
	var out []uint64
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpLapse {
			out = append(out, e.Epoch)
		}
	}
	return out
}

func claimsOf(s *factory.State, id string) int {
	n := 0
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == "claim" {
			n++
		}
	}
	return n
}

// Item 1: a terminal manager that starts the session and then exits 1 is
// asked by session; the session lives, so it is the session, and the
// headless fallback is never started beside it.
func TestServeKeepsOneSessionWhenTheManagerFailsAfterStarting(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	writeFile(t, filepath.Join(x.agentDir, "manager-exit"), "1")
	id := x.story(t, "one writer", "slow")
	s, log := x.until(t, 6, atJudge(id), "--tick", "100ms")
	if w := x.writers(t, id); len(w) != 1 {
		t.Fatalf("%d sessions wrote %s: %v\n%s", len(w), id, w, log)
	}
	l := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
	if len(l) != 1 || l[0].Launcher != "hc" || l[0].Fallback != "" {
		t.Fatalf("launches: %+v", l)
	}
	if n := len(lapsesOf(s, id)); n != 0 {
		t.Fatalf("%d lapses", n)
	}
}

// Item 1: a probe that fails to run (unknown) is not a session's death:
// the session is kept, its lease renewed, and nothing is launched beside it.
func TestServeToleratesATransientProbeFailure(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	writeFile(t, filepath.Join(x.agentDir, "probe-fail"), "3")
	id := x.story(t, "flaky probe", "slow")
	s, log := x.until(t, 6, atJudge(id), "--tick", "100ms")
	if w := x.writers(t, id); len(w) != 1 {
		t.Fatalf("%d sessions wrote %s: %v\n%s", len(w), id, w, log)
	}
	if n := len(lapsesOf(s, id)); n != 0 || claimsOf(s, id) != 1 {
		t.Fatalf("%d lapses, %d claims\n%s", n, claimsOf(s, id), log)
	}
	if b, _ := os.ReadFile(filepath.Join(x.agentDir, "probe-fail")); strings.TrimSpace(string(b)) != "0" {
		t.Fatalf("the probe was not asked through its failures: %s", b)
	}
	if !strings.Contains(log, "probe failed") {
		t.Fatalf("the unknown probes were not reported:\n%s", log)
	}
}

// Item 2: a lease that expires under a live session (renewal refused) is
// settled by its supervisor: the session is stopped, then exactly one
// lapse is recorded for the epoch, and only then is the story dispatched
// again.
func TestDriverStopsALiveSessionWhenItsLeaseExpires(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "hangs", "hang")
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	pidFile := filepath.Join(x.agentDir, "pid-"+id+"-1")
	for range 3 {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the first session", p.log.String, func() bool { _, err := os.Stat(pidFile); return err == nil })
	pid := pidOf(t, pidFile)
	p.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	waitFor(t, "the lapse", p.log.String, func() bool { s, _ := p.f.Snapshot(); return len(lapsesOf(s, id)) == 1 })
	if running(pid) {
		t.Fatalf("the session of the expired lease still runs\n%s", p.log.String())
	}
	if err := p.d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := p.f.Snapshot()
	if got := lapsesOf(s, id); !slices.Equal(got, []uint64{1}) || claimsOf(s, id) != 2 || s.Items[id].Lease == nil || s.Items[id].Lease.Epoch != 2 {
		t.Fatalf("lapses %v, claims %d, lease %+v\n%s", got, claimsOf(s, id), s.Items[id].Lease, p.log.String())
	}
	next := filepath.Join(x.agentDir, "pid-"+id+"-2")
	waitFor(t, "the second session", p.log.String, func() bool { _, err := os.Stat(next); return err == nil })
	pidOf(t, next)
}

// Item 2: a driver that stopped leaves its session running; the next
// driver settles the expired epoch with exactly one lapse, finds the
// session still running in the tree and stops it before the new epoch's
// session starts there.
func TestARestartedDriverStopsTheOldSessionBeforeRedispatch(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "survives a restart", "hang")
	first := x.inProcess(t, nil)
	ctx1, stop := context.WithCancel(context.Background())
	for range 3 {
		if err := first.d.Sweep(ctx1); err != nil {
			t.Fatal(err)
		}
	}
	pidFile := filepath.Join(x.agentDir, "pid-"+id+"-1")
	waitFor(t, "the first session", first.log.String, func() bool { _, err := os.Stat(pidFile); return err == nil })
	pid := pidOf(t, pidFile)
	stop()
	first.d.Wait()
	if !running(pid) {
		t.Fatal("stopping the driver stopped its session")
	}
	second := x.inProcess(t, nil)
	second.skew.Store(int64(2 * factory.LeaseSeconds * time.Second))
	ctx2, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); second.d.Wait() }()
	if err := second.d.Sweep(ctx2); err != nil {
		t.Fatal(err)
	}
	s, _ := second.f.Snapshot()
	if got := lapsesOf(s, id); !slices.Equal(got, []uint64{1}) || claimsOf(s, id) != 2 {
		t.Fatalf("lapses %v, claims %d\n%s", got, claimsOf(s, id), second.log.String())
	}
	if running(pid) {
		t.Fatalf("the old session still runs\n%s", second.log.String())
	}
	watched := filepath.Join(x.agentDir, "watched-"+id+"-2")
	waitFor(t, "the second session", second.log.String, func() bool { _, err := os.Stat(watched); return err == nil })
	if b, _ := os.ReadFile(watched); strings.TrimSpace(string(b)) != "dead" {
		t.Fatalf("the second session started beside the first (%s)", b)
	}
	next := filepath.Join(x.agentDir, "pid-"+id+"-2")
	waitFor(t, "the second session's pid", second.log.String, func() bool { _, err := os.Stat(next); return err == nil })
	pidOf(t, next)
}

// Item 3: a sweep that chose to check revision A at the unit station is
// stale once the story was returned and came back with revision B: its run
// is refused and records nothing, and B is checked on its own (and fails).
func TestAStaleSweepCannotAdvanceANewerRevision(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "stale", "break-on-rework")
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	snap := func() *factory.State {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	x.until(t, 6, func(s *factory.State) bool { return s.Items[id].Station == "unit" })
	stale := gate.ExpectOf(snap(), id)
	a := stale.Revision
	// Another sweep: A fails (flaky) and returns to code; B is presented
	// and brought back to unit.
	flaky := filepath.Join(x.agentDir, "flaky")
	writeFile(t, flaky, "")
	x.serve(t)
	if it := snap().Items[id]; it.Station != "code" {
		t.Fatalf("A was not returned: %+v", it)
	}
	os.Remove(flaky)
	s, log := x.until(t, 6, func(s *factory.State) bool { it := s.Items[id]; return it.Station == "unit" && it.Git.Pushed != a })
	n := len(s.Events)
	if _, err := gate.RunExpect(gate.WithSlotDir(t.Context(), x.c.slots), f, x.repo, id, stale); !errors.Is(err, gate.ErrStale) {
		t.Fatalf("the stale run: %v\n%s", err, log)
	}
	if _, err := gate.Run(gate.WithSlotDir(t.Context(), x.c.slots), f, x.repo, id, stale.Base, a); err == nil {
		t.Fatal("A was checked in B's place")
	}
	if after := snap(); len(after.Events) != n || after.Items[id].Station != "unit" {
		t.Fatalf("the stale run recorded: %v", after.Events[n:])
	}
	x.serve(t)
	it := snap().Items[id]
	if it.Station != "code" || it.Rejections["unit"] != 2 {
		t.Fatalf("B was not checked on its own: %+v", it)
	}
}

type fixedJudge struct{ v factory.Verdict }

func (j fixedJudge) Judge(context.Context, string) (factory.Verdict, error) { return j.v, nil }

// Item 4: the judge seam is wait-only. At a station with an enforced check
// that fails and an observe judge, a Judge reporting pass or reject moves
// nothing and records nothing; a wait is recorded.
func TestTheJudgeSeamCannotPassAStation(t *testing.T) {
	x := driverRepo(t, false)
	x.reapply(t, func(wf string) string {
		return strings.Replace(wf, backlogLine, "backlog = { gates = [\"strict\", \"review\"], next = \"code\" }", 1)
	})
	id := x.story(t, "judged", "")
	n := len(snapshotOf(t, x.project).Events)
	for _, v := range []factory.Verdict{{Result: "pass"}, {Result: "reject", Findings: []factory.Finding{{ID: "acceptance-unmet", Text: "no"}}}} {
		p := x.inProcess(t, fixedJudge{v})
		if err := p.d.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		s := snapshotOf(t, x.project)
		if it := s.Items[id]; it.Station != "backlog" || len(it.Completed) != 0 || len(it.Rejections) != 0 || len(s.Events) != n {
			t.Fatalf("a %s through the seam moved the story: %+v %v\n%s", v.Result, it, s.Events[n:], p.log.String())
		}
	}
	p := x.inProcess(t, fixedJudge{factory.Verdict{Result: "wait", Cause: "judging"}})
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if it := snapshotOf(t, x.project).Items[id]; it.Station != "backlog" || it.CheckWait == nil || it.CheckWait.Gate != "review" || it.CheckWait.Cause != "judging" {
		t.Fatalf("wait: %+v", it.CheckWait)
	}
}

// Item 5: a station that declares outputs is rejected by validate/apply (D2),
// and on an already-applied legacy policy the driver and satelle done still
// refuse to advance without attachments: since x01 D2 the driver records one
// not-built hold (it was a wait repeated every sweep); a person unparks the
// item to work it by hand.
func TestStationsWithOutputsWait(t *testing.T) {
	t.Parallel()
	applyLegacy := func(t *testing.T, x *driverFixture, edit func(string) string) {
		t.Helper()
		path := filepath.Join(x.project, "workflows", "delivery.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := edit(strings.Replace(string(b), "version = 1", "version = 2", 1))
		writeFile(t, path, text)
		rev := commit(t, x.repo, "outputs policy")
		// D2: validate and policy apply now refuse stations declaring outputs.
		if out := x.c.expect(2, x.repo, "policy", "apply", "main"); !strings.Contains(out, "satelle attach") {
			t.Fatalf("policy apply accepted outputs: %s", out)
		}
		// Apply directly via PolicySource without Diagnose to verify the runtime
		// defense-in-depth for ledgers applied before D2.
		f, err := factory.Open(filepath.Join(x.project, "runtime"))
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var owner string
		for name, p := range s.Authority {
			if p.Person {
				owner = name
				break
			}
		}
		if _, err := f.ApplyPolicy(owner, "", func(kernel.Authority, string) (kernel.Process, string, error) {
			p, err := policy.Load(x.repo, rev)
			if err != nil {
				return kernel.Process{}, "", err
			}
			return p.Process, p.Revision, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	x := driverRepo(t, false)
	applyLegacy(t, x, func(wf string) string {
		return strings.Replace(wf, backlogLine, "backlog = { gates = [\"story-shape\"], outputs = [\"brief\"], next = \"code\" }", 1)
	})
	fields := x.story(t, "needs a brief", "")
	x.serve(t)
	it := snapshotOf(t, x.project).Items[fields]
	if it.Station != "backlog" || it.Hold == nil || it.Hold.Obligation != factory.NotBuilt || !strings.Contains(it.Hold.Evidence, "requires outputs (brief)") {
		t.Fatalf("fields station: %+v %+v", it, it.Hold)
	}
	held := len(snapshotOf(t, x.project).Events)
	x.serve(t)
	if n := len(snapshotOf(t, x.project).Events); n != held {
		t.Fatalf("a second sweep recorded %d more events on a held item", n-held)
	}

	// The worktree station: an operator presents without the report.
	x = driverRepo(t, false)
	applyLegacy(t, x, func(wf string) string {
		return strings.Replace(wf, "commands = [\"unit\"]\n", "commands = [\"unit\"]\noutputs = [\"report\"]\n", 1)
	})
	tree := x.story(t, "needs a report", "")
	if it := snapshotOf(t, x.project).Items[tree]; it.Station != "code" {
		t.Fatalf("intake: %+v", it)
	}
	x.serve(t)
	if s := snapshotOf(t, x.project); claimsOf(s, tree) != 0 || s.Items[tree].Hold == nil || !strings.Contains(s.Items[tree].Hold.Evidence, "requires outputs (report)") {
		t.Fatalf("dispatched without its outputs: %+v", s.Items[tree])
	}
	x.c.expect(2, x.repo, "open", tree, "--no-launch")
	x.c.expect(0, x.repo, "unpark", tree, "--why", "worked by hand")
	x.c.expect(0, x.repo, "open", tree, "--no-launch")
	wt := filepath.Join(x.wtRoot, tree)
	writeFile(t, filepath.Join(wt, "work.txt"), "by hand\n")
	git(t, wt, "add", "work.txt")
	x.c.expect(0, wt, "commit", "-m", "by hand")
	x.c.expect(0, wt, "push")
	// Round 2 item 4: satelle done refuses before changing anything.
	before := snapshotOf(t, x.project)
	if out := x.c.expect(2, wt, "done"); !strings.Contains(out, "requires outputs report") {
		t.Fatalf("done without the report: %s", out)
	}
	s := snapshotOf(t, x.project)
	if _, ok := s.PresentedRevision(tree); ok || s.Items[tree].Lease == nil || len(s.Events) != len(before.Events) {
		t.Fatalf("a refused done changed the ledger: %+v %v", s.Items[tree].Lease, s.Events[len(before.Events):])
	}
	x.serve(t)
	s = snapshotOf(t, x.project)
	if it := s.Items[tree]; it.Station != "code" || len(it.Completed) != 1 || len(evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, tree)) != 1 {
		t.Fatalf("moved on without its report: %+v", it)
	}
}

// Judge integration (S10 after S12): one story from intake to done with no
// person typing a transition. The performer (claude, family anthropic)
// writes the code; the checks pass; a cold reviewer of another family
// (grok, xai) requests changes; the story returns to code with the review's
// findings in the rework prompt; the rework is reviewed and approved, and
// the story is done.
func TestServeDrivesAStoryThroughReviewAndReworkToDone(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1) // the fake reviewer answers by launch order: one gate at a time
	id := x.story(t, "reviewed end to end", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "reject-once")
	before := len(snapshotOf(t, x.project).Events)
	s, log := x.until(t, 12, func(s *factory.State) bool { return s.Items[id].Done }, "--tick", "100ms")
	it := s.Items[id]
	if it.Epoch != 2 || it.Rejections["approval"] != 1 || it.Hold != nil || !slices.Contains(it.Completed, "approval") {
		t.Fatalf("done: %+v\n%s", it, log)
	}
	for _, e := range s.Events[before:] {
		if e.ActorKind == "person" {
			t.Fatalf("a person's event: %+v", e)
		}
	}
	type ret struct {
		From, To, Gate string
		Findings       []factory.Finding
		Failed         []struct {
			Gate     string
			Findings []factory.Finding
		}
	}
	returns := evidenceOf[ret](t, s, factory.OpReturn, id)
	if len(returns) != 1 || returns[0].From != "approval" || returns[0].To != "code" || returns[0].Gate != "review" ||
		len(returns[0].Failed) != 1 || len(returns[0].Failed[0].Findings) != 1 || returns[0].Findings[0].ID != "acceptance-unmet" {
		t.Fatalf("returns: %+v\n%s", returns, log)
	}
	rework := x.prompt(t, id, 2)
	for _, want := range []string{"Situation: rework", "review: acceptance-unmet (work-" + id + ".txt:1) [AC1]: the holder is never shown"} {
		if !strings.Contains(rework, want) {
			t.Fatalf("the rework prompt lacks %q:\n%s", want, rework)
		}
	}
	// Each review verdict was recorded once, by the reviewer that gave it.
	var reviews []string
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpGateResult && e.Station == "approval" {
			var r factory.CheckResult
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				t.Fatal(err)
			}
			reviews = append(reviews, r.Gate+"="+r.Result+"/"+e.Actor)
		}
	}
	if got := strings.Join(reviews, ","); got != "review=reject/grok,approve=pass/grok,review=pass/grok,approve=pass/grok" {
		t.Fatalf("review results: %s", got)
	}
	n := len(s.Events)
	x.serve(t)
	if after := snapshotOf(t, x.project); len(after.Events) != n {
		t.Fatalf("a done story was worked again: %v", after.Events[n:])
	}
}
