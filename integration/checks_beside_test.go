package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const slowUnit = `#!/bin/sh
dir=%s
id=$(ls work-*.txt 2>/dev/null | sed -n 's/^work-\(.*\)\.txt$/\1/p' | head -1)
echo "$id" >> "$dir/unit-starts"
mkdir "$dir/unit-running" 2>/dev/null || echo "$id" >> "$dir/unit-overlap"
while [ ! -e "$dir/unit-go" ]; do sleep 0.05; done
rmdir "$dir/unit-running" 2>/dev/null
exit 0
`

func (x *driverFixture) slowUnit(t *testing.T) {
	t.Helper()
	path := filepath.Join(x.agentDir, "unit.sh")
	writeFile(t, path, fmt.Sprintf(slowUnit, x.agentDir))
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func (x *driverFixture) releaseUnit(t *testing.T) {
	t.Helper()
	writeFile(t, filepath.Join(x.agentDir, "unit-go"), "")
}

func (x *driverFixture) unitStarts() []string {
	b, _ := os.ReadFile(filepath.Join(x.agentDir, "unit-starts"))
	return strings.Fields(string(b))
}

func checkingAt(p *inProcess, id, station string) bool {
	return strings.Contains(p.log.String(), id+": checking at "+station+" beside the sweep")
}

func unitResults(t *testing.T, s *factory.State, id string) []string {
	t.Helper()
	var out []string
	for _, r := range evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id) {
		if r.Gate == "unit" {
			out = append(out, r.Result)
		}
	}
	return out
}

func (p *inProcess) snapshot(t *testing.T) *factory.State {
	t.Helper()
	s, err := p.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func atStation(station string, ids ...string) func(*factory.State) bool {
	return func(s *factory.State) bool {
		for _, id := range ids {
			if s.Items[id].Station != station {
				return false
			}
		}
		return true
	}
}

func TestAC1AC2ASlowCheckRunsBesideTheSweepWhileAnotherStoryIsDispatched(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.slowUnit(t)
	a := x.story(t, "checked slowly", "")
	p := x.inProcess(t, nil)
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.releaseUnit(t); cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, "the slow check of "+a, 90*time.Second, func(*factory.State) bool { return slices.Contains(x.unitStarts(), a) })

	b := x.story(t, "dispatched beside the check", "hang")
	c := x.story(t, "waiting for the check slot", "")
	claimed := 0
	for sweep := 1; sweep <= 10 || !checkingAt(p, c, "unit"); sweep++ {
		if sweep > 600 {
			t.Fatalf("AC1: %s never reached its check\n%s", c, p.log.String())
		}
		start := time.Now()
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); testutil.Overran(took, 15*time.Second) {
			t.Fatalf("AC1: sweep %d took %s beside the running suite\n%s", sweep, took, p.log.String())
		}
		if claimed == 0 && p.snapshot(t).Items[b].Lease != nil {
			claimed = sweep
		}
		time.Sleep(50 * time.Millisecond)
	}
	if claimed < 1 || claimed > 2 {
		t.Fatalf("AC2: %s was claimed in sweep %d, want within two sweeps\n%s", b, claimed, p.log.String())
	}
	s := p.snapshot(t)
	if got := unitResults(t, s, a); len(got) != 0 {
		t.Fatalf("AC1: a result was recorded while the suite still runs: %v", got)
	}
	if got := unitResults(t, s, c); len(got) != 0 {
		t.Fatalf("AC1: a result was recorded while the suite waits for the slot: %v", got)
	}
	if got := x.unitStarts(); !slices.Equal(got, []string{a}) {
		t.Fatalf("AC1: unit ran for %v while %s held the slot, want only %s", got, a, a)
	}
	pid := filepath.Join(x.agentDir, "pid-"+b+"-1")
	waitFor(t, "the session of "+b, p.log.String, func() bool { return exists(pid) })
	killAll(t, pid)

	x.releaseUnit(t)
	s = p.sweepUntil(t, ctx, "both checked stories at approval", 90*time.Second, atStation("approval", a, c))
	for _, id := range []string{a, c} {
		if got := unitResults(t, s, id); !slices.Equal(got, []string{"pass"}) {
			t.Fatalf("AC1: %s unit results %v, want one pass\n%s", id, got, p.log.String())
		}
	}
	if exists(filepath.Join(x.agentDir, "unit-overlap")) {
		t.Fatal("AC4: two suites ran on one slot at once")
	}
}

type countingLedger struct {
	*factory.Factory
	passes atomic.Int64
}

func (c *countingLedger) Snapshot() (*factory.State, error) {
	c.passes.Add(1)
	return c.Factory.Snapshot()
}

func TestAC3ReviewsAndTheTrainStartWhileAnotherStorysCheckRuns(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	a := x.story(t, "awaiting review", "")
	x.toApproval(t, a)
	x.slowUnit(t)
	c := x.story(t, "checked slowly", "")
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.releaseUnit(t); x.release(t, a); cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, "the slow check of "+c, 90*time.Second, func(*factory.State) bool { return slices.Contains(x.unitStarts(), c) })

	train := &countingLedger{Factory: p.f}
	p.d.Train = &driver.Train{Ledger: train, Actor: "satelle", Control: x.repo, Log: p.log}
	p.d.Judge = nil
	before := train.passes.Load()
	reviewed, trained := 0, 0
	for sweep := 1; sweep <= 2; sweep++ {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if reviewed == 0 && strings.Contains(p.log.String(), a+": reviewing at approval") {
			reviewed = sweep
		}
		for deadline := time.Now().Add(time.Second); trained == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if train.passes.Load() > before {
				trained = sweep
			}
		}
	}
	if reviewed == 0 {
		t.Fatalf("AC3: the review of %s did not start within two sweeps\n%s", a, p.log.String())
	}
	if trained == 0 {
		t.Fatalf("AC3: no train pass started within two sweeps\n%s", p.log.String())
	}
	waitFor(t, "the review sessions of "+a, p.log.String, func() bool { return len(reviewCalls(x, a)) >= 1 })
	if got := unitResults(t, p.snapshot(t), c); len(got) != 0 {
		t.Fatalf("AC3: %s's suite finished before the review started: %v", c, got)
	}
}

func TestAC4StoriesWaitingForTheCheckSlotAreServedInArrivalOrderOneAtATime(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.slowUnit(t)
	a := x.story(t, "holds the check slot", "")
	p := x.inProcess(t, nil)
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.releaseUnit(t); cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, "the slow check of "+a, 90*time.Second, func(*factory.State) bool { return slices.Contains(x.unitStarts(), a) })
	b := x.story(t, "second at the check", "")
	c := x.story(t, "third at the check", "")
	p.sweepUntil(t, ctx, "both later checks queued", 90*time.Second, func(*factory.State) bool {
		return checkingAt(p, b, "unit") && checkingAt(p, c, "unit")
	})
	for range 3 {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	log := p.log.String()
	arrivals := []string{a, b, c}
	slices.SortFunc(arrivals, func(i, j string) int {
		return strings.Index(log, i+": checking at unit") - strings.Index(log, j+": checking at unit")
	})
	if got := x.unitStarts(); !slices.Equal(got, []string{a}) {
		t.Fatalf("AC4: unit ran for %v while %s held the slot", got, a)
	}

	x.releaseUnit(t)
	p.sweepUntil(t, ctx, "all three at approval", 90*time.Second, atStation("approval", a, b, c))
	if got := x.unitStarts(); !slices.Equal(got, arrivals) {
		t.Fatalf("AC4: served %v, want the arrival order %v\n%s", got, arrivals, p.log.String())
	}
	if exists(filepath.Join(x.agentDir, "unit-overlap")) {
		t.Fatal("AC4: two suites ran on one slot at once")
	}
}

func TestAC5AnInterruptedSuiteRecordsNothingAndRunsAgain(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.slowUnit(t)
	a := x.story(t, "interrupted at its check", "")
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	p.sweepUntil(t, ctx, "the slow check of "+a, 90*time.Second, func(*factory.State) bool { return slices.Contains(x.unitStarts(), a) })
	cancel()
	p.d.Wait()
	s := p.snapshot(t)
	it := s.Items[a]
	if got := unitResults(t, s, a); len(got) != 0 {
		t.Fatalf("AC5: the interrupted run recorded %v", got)
	}
	if it.Station != "unit" || it.Hold != nil || it.CheckWait != nil || it.Rejections["unit"] != 0 {
		t.Fatalf("AC5: after the interruption: station %s hold %+v wait %+v rejections %v", it.Station, it.Hold, it.CheckWait, it.Rejections)
	}
	if !strings.Contains(p.log.String(), a+": checks at unit interrupted") {
		t.Fatalf("AC5: the interruption was not logged\n%s", p.log.String())
	}

	next := x.inProcess(t, nil)
	ctx, cancel = context.WithCancel(context.Background())
	defer func() { x.releaseUnit(t); cancel(); next.d.Wait() }()
	next.sweepUntil(t, ctx, "the suite presented again", 60*time.Second, func(*factory.State) bool { return len(x.unitStarts()) == 2 })
	x.releaseUnit(t)
	s = next.sweepUntil(t, ctx, a+" at approval", 60*time.Second, atStation("approval", a))
	if got := unitResults(t, s, a); !slices.Equal(got, []string{"pass"}) || s.Items[a].Rejections["unit"] != 0 {
		t.Fatalf("AC5: after the second run: results %v rejections %v\n%s", got, s.Items[a].Rejections, next.log.String())
	}
}

func TestAC7StatusShowsWhyAQueuedStoryIsNotDispatched(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	a1 := x.story(t, "holds one slot", "hang")
	a2 := x.story(t, "holds the other slot", "hang")
	queue := func(id string) string {
		var fr frame.Frame
		if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "status", "--json")), &fr); err != nil {
			t.Fatal(err)
		}
		for _, st := range fr.Stories {
			if st.ID == id {
				return st.Queue
			}
		}
		t.Fatalf("AC7: %s is not in the frame", id)
		return ""
	}
	if got := queue(a1); got != frame.QueueSweep {
		t.Fatalf("AC7: before a sweep %s shows %q", a1, got)
	}
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, a1+" and "+a2+" claimed", 30*time.Second, func(s *factory.State) bool {
		return s.Items[a1].Lease != nil && s.Items[a2].Lease != nil
	})
	for _, a := range []string{a1, a2} {
		pid := filepath.Join(x.agentDir, "pid-"+a+"-1")
		waitFor(t, "the session of "+a, p.log.String, func() bool { return exists(pid) })
		killAll(t, pid)
	}

	b := x.story(t, "queued behind them", "")
	if got := queue(b); !strings.HasPrefix(got, frame.QueueNoSlot) || !strings.Contains(got, "max_parallel 2") ||
		!strings.Contains(got, a1+" (claude)") || !strings.Contains(got, a2+" (claude)") {
		t.Fatalf("AC7: %s shows %q, want no performer slot held by %s and %s", b, got, a1, a2)
	}
	out := x.c.expect(0, x.repo, "status")
	if !strings.Contains(out, "queued: "+frame.QueueNoSlot) {
		t.Fatalf("AC7: satelle status does not say why %s is queued:\n%s", b, out)
	}
	for _, a := range []string{a1, a2} {
		if !strings.Contains(out, a+" (claude)") {
			t.Fatalf("AC7: satelle status hides slot holder %s:\n%s", a, out)
		}
	}
}
