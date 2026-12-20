//go:build perf

package factory

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func measureReads(t *testing.T, v *LedgerView, n int) perf.Cost {
	t.Helper()
	return perf.Measure(n, func(int) { readTimes(t, v, 1) })
}

func measureCommitsRead(t *testing.T, f *Factory, v *LedgerView, ids []string, n int) perf.Cost {
	t.Helper()
	return perf.Measure(n, func(i int) {
		renewOne(t, f, ids, i)
		readTimes(t, v, 1)
	})
}

func measureReadsAfterAnotherWriter(t *testing.T, other *Factory, v *LedgerView, ids []string, n int) perf.Cost {
	t.Helper()
	var cost perf.Cost
	for i := range n {
		renewOne(t, other, ids, i)
		cost = cost.Plus(perf.Span(func() { readTimes(t, v, 1) }))
	}
	return cost.Per(n)
}

func medianCost(costs []perf.Cost) perf.Cost {
	cpus, bytes := make([]time.Duration, len(costs)), make([]uint64, len(costs))
	for i, c := range costs {
		cpus[i], bytes[i] = c.CPU, c.Bytes
	}
	slices.Sort(cpus)
	slices.Sort(bytes)
	return perf.Cost{CPU: cpus[len(cpus)/2], Bytes: bytes[len(bytes)/2]}
}

func TestAReadAndACommandCostLittleOnALargeLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	large := viewedFlatLedger(t, 10_000, 50)
	const rounds, reads, commits = 3, 1000, 100
	var rl, cl perf.Cost
	for r := range rounds {
		arl, acl := measureReads(t, large.v, reads), measureCommitsRead(t, large.f, large.v, large.ids, commits)
		if r == 0 {
			rl, cl = arl, acl
			continue
		}
		rl, cl = perf.Best(rl, arl), perf.Best(cl, acl)
	}
	perf.ReportDuration(t, "cpu-per-read-at-an-unchanged-head-at-10000-events", rl.CPU, 2.5, 20*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-read-at-an-unchanged-head-at-10000-events", rl.Bytes, 1.5, 4<<10)
	perf.ReportDuration(t, "cpu-per-command-and-read-at-10000-events", cl.CPU, 2.5, 100*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-command-and-read-at-10000-events", cl.Bytes, 1.5, 64<<10)
}

func TestAReadAfterAnotherWritersCommitCostsLittleOnALargeLedger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	large := viewedFlatLedger(t, 10_000, 500)
	largeOther := &Factory{Store: NewCachedLedger(large.store)}
	renewOne(t, largeOther, large.ids, 0)
	const rounds, commits = 3, 50
	var l perf.Cost
	for r := range rounds {
		al := measureReadsAfterAnotherWriter(t, largeOther, large.v, large.ids, commits)
		if r == 0 {
			l = al
			continue
		}
		l = perf.Best(l, al)
	}
	perf.ReportDuration(t, "cpu-per-read-after-another-writer-at-10000-events", l.CPU, 2.5, 200*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-read-after-another-writer-at-10000-events", l.Bytes, 1.5, 64<<10)
}
