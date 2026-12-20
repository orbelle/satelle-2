//go:build perf

package driver

import (
	"testing"
	"time"
)

func TestAC1AC2NextPacesTheSweepsThatProveAReloadedBuildWithinItsHealthWindow(t *testing.T) {
	f, _, _ := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir(), Tick: time.Hour, RetryWait: time.Hour}
	before := time.Now()
	d.health = &health{deadline: before.Add(8 * time.Second)}
	if got := d.Next(); got.Before(before.Add(time.Second)) || got.After(time.Now().Add(2*time.Second)) {
		t.Fatalf("AC1: with %d sweeps to prove the build in 8s, the next sweep is due in %s, want 2s", HealthSweeps, got.Sub(before))
	}
	d.health.sweeps = HealthSweeps - 1
	before = time.Now()
	if got := d.Next(); got.Before(before.Add(3*time.Second)) || got.After(time.Now().Add(4*time.Second)) {
		t.Fatalf("AC1: with one sweep left in 8s, the next sweep is due in %s, want 4s", got.Sub(before))
	}
	d.health.deadline = time.Now()
	if got := d.Next(); got.After(time.Now().Add(provingFloor)) {
		t.Fatalf("AC1: a window at its deadline put the next sweep %s away, want at most %s", time.Until(got), provingFloor)
	}
	d.health = nil
	d.RetryWait = 10 * time.Second
	if got := d.Next(); got.Before(time.Now().Add(time.Minute)) {
		t.Fatalf("with nothing to prove or record the next sweep is due in %s", time.Until(got))
	}
	d.unrecorded = true
	before = time.Now()
	if got := d.Next(); got.Before(before.Add(9*time.Second)) || got.After(time.Now().Add(d.RetryWait)) {
		t.Fatalf("AC2: an unrecorded rollback is retried in %s, want the retry wait %s", got.Sub(before), d.RetryWait)
	}
}
