package serverload

import (
	"testing"
	"time"
)

func TestAC1AC2ServerUnderItsLimitsTakesTheSeedAndServesADriverAndTUIs(t *testing.T) {
	l := Production
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 1500, 30, 100<<10, 8<<20
	l.Run, l.Renew, l.Command = 20*time.Second, 5*time.Second, time.Second
	l.P95, l.Max, l.Drift = 5*time.Second, 15*time.Second, 5
	r, logs, err := Measure(t.Context(), t.TempDir(), "test", l)
	if err != nil {
		t.Fatalf("AC1: %v", err)
	}
	if r.CPUs != 0.25 || r.MemoryLimit != 1<<30 {
		t.Errorf("AC1: satelle-server ran with %v CPUs and %d bytes, want a 25%% quota of one CPU and 1 GiB", r.CPUs, r.MemoryLimit)
	}
	if r.Events != l.Events || r.SeedBytes < l.SeedBytes || r.SeedTook <= 0 || r.MemoryPeak <= 0 {
		t.Errorf("AC1: seeded %d events in a %d byte archive in %s, memory peak %d", r.Events, r.SeedBytes, r.SeedTook, r.MemoryPeak)
	}
	if len(r.Breaches) > 0 {
		t.Fatalf("AC1 AC2: %v\n%s", r.Breaches, logs)
	}
	if r.Commands < 10 || r.Requests <= r.Commands || r.P50 <= 0 || r.P95 < r.P50 || r.Max < r.P95 || r.First <= 0 || r.Last <= 0 {
		t.Fatalf("AC2: %+v", r)
	}
}
