//go:build perf

package driver

import (
	"context"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestAC1AStubbornSessionIsKilledOnlyAfterTheGrace(t *testing.T) {
	x := exitedStubbornSession(t)
	began := time.Now()
	st, ended := reapSession(context.Background(), x.group)
	took := time.Since(began)
	x.reaped(t, st, ended)
	if took < stopGrace {
		t.Fatalf("AC1: a process that ignored SIGTERM was killed after %s, before the %s grace", took, stopGrace)
	}
	perf.ReportDuration(t, "reap-of-a-stubborn-session", took, 3, 5*time.Second)
}

func TestAC1AReapOfASessionHeedingSIGTERMTakesNoGrace(t *testing.T) {
	group, _ := exitedHeedingSession(t)
	began := time.Now()
	reapSession(context.Background(), group)
	perf.ReportDuration(t, "reap-of-a-session-heeding-sigterm", time.Since(began), 3, 2*time.Second)
}
