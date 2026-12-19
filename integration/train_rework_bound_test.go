//go:build !race

package integration

import (
	"github.com/orbelle/satelle/v2/factory"
	"strings"
	"testing"
	"time"
)

// Must-fix 5: a lease the driver cannot renew lapses and stops the work in
// flight (here a slow integration run) at nine tenths of the lease: nothing
// is recorded under it and nothing lands.
func TestTrainWorkStopsWhenItsLeaseLapses(t *testing.T) {
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	x.approve(x.f, "Slow to test", map[string]string{"slow": "x\n"})
	before := x.remoteMain()
	h := &hubDown{TrainLedger: x.f}
	h.down.Store(true)
	tr := x.train(h, "satelle", x.repo)
	tr.Lease, tr.Tick = 1500*time.Millisecond, 100*time.Millisecond
	start := time.Now()
	x.sweep(tr)
	if took := time.Since(start); took > 15*time.Second { // the slow check sleeps 30s: a wide margin on a loaded gate host
		t.Fatalf("the work ran %s past its lapsed lease\n%s", took, x.logged())
	}
	s := x.state(x.f)
	c := candidates(s)[0]
	for _, e := range events(s, c.ID, factory.OpTrainStep) {
		if strings.Contains(e.Evidence, "\"step\":\"tested\"") {
			t.Fatalf("a step was recorded after the lease lapsed: %s", e.Evidence)
		}
	}
	if len(events(s, c.ID, factory.OpGateResult)) != 0 || x.remoteMain() != before {
		t.Fatalf("the lapsed work went on\n%s", x.logged())
	}
	if !strings.Contains(x.logged(), "lapsed unrenewed") {
		t.Fatalf("no lapse logged\n%s", x.logged())
	}
}
