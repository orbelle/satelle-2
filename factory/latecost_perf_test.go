//go:build perf

package factory

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func (o *observedFlat) measure(t *testing.T, n int) perf.Cost {
	t.Helper()
	return perf.Measure(n, func(int) { o.record(t) })
}

func TestObservationsAtAnUnchangedHeadCostLittleOnALargeLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	large := observedFlatLedger(t, 10_000, 50)
	large.record(t)
	const rounds, n = 3, 500
	var l perf.Cost
	for r := range rounds {
		al := large.measure(t, n)
		if r == 0 {
			l = al
			continue
		}
		l = perf.Best(l, al)
	}
	perf.ReportDuration(t, "cpu-per-observation-at-10000-events", l.CPU, 2.5, 50*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-observation-at-10000-events", l.Bytes, 1.5, 8<<10)
}

func TestAnObservationAllocatesLittleOnALargeLedgerWithFewItems(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	large := observedFlatLedger(t, 10_000, 500)
	large.record(t)
	const rounds = 31
	var larges []perf.Cost
	for range rounds {
		larges = append(larges, large.measure(t, 1))
	}
	perf.ReportBytes(t, "allocated-per-observation-at-10000-events-and-40-items", medianCost(larges).Bytes, 1.5, 8<<10)
}
