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

func TestAC1ObservationsAtAnUnchangedHeadLoadTheHeadOnceAndDoNotGrowWithTheItems(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := observedFlatLedger(t, 10_000, 50), observedFlatLedger(t, 100_000, 50)
	small.record(t)
	large.record(t)
	const rounds, n = 5, 1000
	var s, l perf.Cost
	for r := range rounds {
		as, al := small.measure(t, n), large.measure(t, n)
		if r == 0 {
			s, l = as, al
			continue
		}
		s, l = perf.Best(s, as), perf.Best(l, al)
	}
	perf.ReportDuration(t, "cpu-per-observation-at-the-smaller-item-count", s.CPU, 2.5, 50*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-observation-at-ten-times-the-items", l.CPU, 2.5, 50*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-observation-at-ten-times-the-items", l.Bytes, 1.5, 8<<10)
}

func TestAC2AnObservationAllocatesTheSameOnALedgerTenTimesLarger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := observedFlatLedger(t, 10_000, 50), observedFlatLedger(t, 100_000, 500)
	small.record(t)
	large.record(t)
	const rounds = 101
	var smalls, larges []perf.Cost
	for range rounds {
		smalls, larges = append(smalls, small.measure(t, 1)), append(larges, large.measure(t, 1))
	}
	s, l := medianCost(smalls), medianCost(larges)
	perf.ReportBytes(t, "allocated-per-observation-at-10000-events", s.Bytes, 1.5, 8<<10)
	perf.ReportBytes(t, "allocated-per-observation-at-100000-events", l.Bytes, 1.5, 8<<10)
}
