//go:build perf

package factory

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func measureCommandMix(t *testing.T, f *Factory, ids []string, from, n, workers int) perf.Cost {
	t.Helper()
	return perf.Measure(1, func(int) { runCommandMix(t, f, ids, from, n, workers) }).Per(n)
}

func TestConcurrentCommandMixCostDoesNotGrowWithTheLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	large := heldMixLedger(t, 10_000, 500)
	const rounds, commands, workers = 3, 100, 4
	var largeCosts []perf.Cost
	for r := range rounds {
		largeCosts = append(largeCosts, measureCommandMix(t, large.f, large.ids, commands*(r+1), commands, workers))
	}
	l := medianCost(largeCosts)
	perf.ReportDuration(t, "cpu-per-command-of-the-mix-at-10000-events", l.CPU, 2.5, 100*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-command-of-the-mix-at-10000-events", l.Bytes, 1.5, 16<<10)
}
