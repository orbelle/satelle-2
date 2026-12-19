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

func TestAReadCostsTheSameOnALedgerTenTimesLarger(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := viewedFlatLedger(t, 10_000, 50), viewedFlatLedger(t, 100_000, 50)
	smallSeal, smallHeader := sealInputs(t, small.f)
	largeSeal, largeHeader := sealInputs(t, large.f)
	const rounds, reads, commits, seals = 5, 2000, 200, 400
	var rs, rl perf.Cost
	var smallCommits, largeCommits []perf.Cost
	for r := range rounds {
		ars, arl := measureReads(t, small.v, reads), measureReads(t, large.v, reads)
		acs, ass := measureCommitsRead(t, small.f, small.v, small.ids, commits), measureSeal(t, smallSeal, smallHeader, seals)
		acl, asl := measureCommitsRead(t, large.f, large.v, large.ids, commits), measureSeal(t, largeSeal, largeHeader, seals)
		smallCommits, largeCommits = append(smallCommits, acs.Less(ass)), append(largeCommits, acl.Less(asl))
		if r == 0 {
			rs, rl = ars, arl
			continue
		}
		rs, rl = perf.Best(rs, ars), perf.Best(rl, arl)
	}
	cs, cl := medianCost(smallCommits), medianCost(largeCommits)
	perf.ReportDuration(t, "cpu-per-read-at-an-unchanged-head-at-100000-events", rl.CPU, 2.5, 20*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-read-at-an-unchanged-head-at-100000-events", rl.Bytes, 1.5, 4<<10)
	perf.ReportDuration(t, "cpu-per-command-and-read-at-10000-events", cs.CPU, 2.5, 100*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-command-and-read-at-100000-events", cl.CPU, 2.5, 100*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-command-and-read-at-100000-events", cl.Bytes, 1.5, 64<<10)
}

func TestAReadAfterAnotherWritersCommitDoesNotGrowWithTheChain(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	small, large := viewedFlatLedger(t, 10_000, 50), viewedFlatLedger(t, 100_000, 500)
	smallOther, largeOther := &Factory{Store: NewCachedLedger(small.store)}, &Factory{Store: NewCachedLedger(large.store)}
	renewOne(t, smallOther, small.ids, 0)
	renewOne(t, largeOther, large.ids, 0)
	const rounds, commits = 5, 100
	var s, l perf.Cost
	for r := range rounds {
		as, al := measureReadsAfterAnotherWriter(t, smallOther, small.v, small.ids, commits), measureReadsAfterAnotherWriter(t, largeOther, large.v, large.ids, commits)
		if r == 0 {
			s, l = as, al
			continue
		}
		s, l = perf.Best(s, as), perf.Best(l, al)
	}
	perf.ReportDuration(t, "cpu-per-read-after-another-writer-at-10000-events", s.CPU, 2.5, 200*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-read-after-another-writer-at-100000-events", l.CPU, 2.5, 200*time.Microsecond)
	perf.ReportBytes(t, "allocated-per-read-after-another-writer-at-100000-events", l.Bytes, 1.5, 64<<10)
}
