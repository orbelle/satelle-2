package integration

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

// pauseAfter is the ledger with a pause after a step is recorded: the
// train's renew ticker fires inside it, as it does in a real driver while
// the work goes on (cleanup, the next snapshot) after the step.
type pauseAfter struct {
	driver.TrainLedger
	step  string
	pause time.Duration
	after func()
}

func (p *pauseAfter) RecordTrain(actor, id string, epoch uint64, step factory.TrainStep) error {
	err := p.TrainLedger.RecordTrain(actor, id, epoch, step)
	if err == nil && step.Step == p.step {
		if p.after != nil {
			p.after()
		}
		time.Sleep(p.pause)
	}
	return err
}

// leaseLines are the logged lines of candidate id about its lease or its
// landing, in order.
func leaseLines(log, id string) []string {
	var out []string
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, id+": ") && (strings.Contains(line, ": train lease ") || strings.Contains(line, ": landed at ")) {
			out = append(out, line)
		}
	}
	return out
}

// sto_b1a7c302 AC1, AC3: a land at the last station ends the candidate's
// lease (factory's StepLanded clears it once the candidate is done). With
// a short lease and tick, renewals fire after the landing is recorded; the
// log says the lease was acquired, the candidate landed and the lease was
// released after the land, and never that it was lost.
func TestTrainLeaseIsReleasedAfterLandNotLost(t *testing.T) {
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	tick := 5 * time.Millisecond
	tr := x.train(&pauseAfter{TrainLedger: x.f, step: factory.StepLanded, pause: 20 * tick}, "satelle", x.repo)
	tr.Tick, tr.Lease = tick, 3*time.Second
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	c := cs[0]
	x.landedOnce(s, c, a)
	if c.Lease != nil {
		t.Fatalf("the landed candidate keeps a lease: %+v", c.Lease)
	}
	lines := leaseLines(x.logged(), c.ID)
	want := []string{
		c.ID + ": train lease epoch 1 acquired",
		c.ID + ": landed at release " + c.Train.Landed[:12],
		c.ID + ": train lease epoch 1 released after land",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lease log lines:\n%s\nwant:\n%s\nfull log:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"), x.logged())
	}
	if strings.Contains(x.logged(), "lost") {
		t.Fatalf("a clean land logged a lost lease:\n%s", x.logged())
	}
}

// sto_b1a7c302 AC2: a lease that really expires mid-work (the hub's clock
// passes its end while the candidate is unlanded) is still logged as lost
// with the hub's reason, and the work under it stops: nothing after the
// merge is recorded under epoch 1. (The same sweep then claims the expired
// candidate afresh and lands it under epoch 2.)
func TestTrainLeaseExpiredMidWorkIsLost(t *testing.T) {
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	tick := 5 * time.Millisecond
	var once sync.Once
	expire := func() { once.Do(func() { x.now.Add(int64(factory.LeaseSeconds+1) * 1000) }) }
	tr := x.train(&pauseAfter{TrainLedger: x.f, step: factory.StepMerged, pause: 200 * tick, after: expire}, "satelle", x.repo)
	tr.Tick, tr.Lease = tick, 3*time.Second
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	c := cs[0]
	log := x.logged()
	if !strings.Contains(log, c.ID+": train lease epoch 1 lost: missing, expired or stale lease") {
		t.Fatalf("an expired lease is not logged as lost with its reason:\n%s", log)
	}
	if strings.Contains(log, "epoch 1 released") {
		t.Fatalf("an expired lease is logged as released:\n%s", log)
	}
	for _, e := range events(s, c.ID, factory.OpTrainStep) {
		if e.Epoch == 1 && !strings.Contains(e.Evidence, `"step":"select"`) && !strings.Contains(e.Evidence, `"step":"merged"`) {
			t.Fatalf("the work went on under the lost lease of epoch 1: %s\n%s", e.Evidence, log)
		}
	}
}
