//go:build !race

package integration

import (
	"context"
	"github.com/orbelle/satelle/v2/factory"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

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
		if took := time.Since(start); took > 15*time.Second {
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
