package kernel

import (
	"testing"
	"time"
)

func TestAC4TheReclaimGraceIsTheDeclaredWindowOfAtLeastFiveMinutesElseTheDefault(t *testing.T) {
	for grace, want := range map[string]time.Duration{"": DefaultReclaimGrace, "15m": 15 * time.Minute, "2h": 2 * time.Hour, "1m": DefaultReclaimGrace, "soon": DefaultReclaimGrace} {
		if got := (Driver{ReclaimGrace: grace}).ReclaimAfter(); got != want {
			t.Errorf("AC4: reclaim_grace %q is %s, want %s", grace, got, want)
		}
	}
	for _, grace := range []string{"", "5m", "15m"} {
		if ds := (Driver{ReclaimGrace: grace}).diagnoseReclaimGrace(); len(ds) != 0 {
			t.Errorf("AC4: reclaim_grace %q: %v", grace, ds)
		}
	}
	for _, grace := range []string{"1m", "soon"} {
		requireDiagnostics(t, Driver{ReclaimGrace: grace}.diagnoseReclaimGrace(), "driver.reclaim_grace", "below 5m0s", "after the default 5m0s")
	}
}
