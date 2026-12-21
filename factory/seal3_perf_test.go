//go:build perf

package factory

import (
	"math"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func sealCost(t *testing.T, n int) func(calls int) time.Duration {
	t.Helper()
	s, ids := sealedFactoryOf(t, n)
	sealOneItemCommit(t, s, ids[n/2], 0)
	events := s.Events[len(s.Events)-1:]
	return func(calls int) time.Duration {
		return perf.Measure(calls, func(int) {
			before, core := headerAt(s, 0), coreHeader(s)
			if next, err := sealedChange(s, events, before, core); err != nil || next == nil {
				t.Fatalf("the seal of a one-item commit of %d items: %v", n, err)
			}
		}).CPU
	}
}

func TestAC1TheSealOfAOneItemCommitCostsTheSameCPUAt800And20000Items(t *testing.T) {
	const rounds, calls = 7, 2000
	small, large := sealCost(t, 800), sealCost(t, 20_000)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	a, b := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for range rounds {
		a, b = min(a, small(calls)), min(b, large(calls))
	}
	r := float64(max(a, b)) / float64(min(a, b))
	m := syntheticManifest(20_000)
	two := bestOf(3, 10, func() { seal2("sha256:head", nil, m) })
	t.Logf("CPU of the seal of a one-item commit: %v at 800 items, %v at 20,000 (%.3f times); seal 2 hashed the whole manifest of 20,000 items in %v on every commit", a, b, r, two)
	if r >= 1.10 {
		t.Errorf("AC1: the seal of a one-item commit costs %v of CPU at 800 items and %v at 20,000, %.3f times apart (under 1.10)", a, b, r)
	}
	perf.ReportDuration(t, "seal-one-item-commit-at-20000-items", b, 2, 50*time.Microsecond)
	perf.ReportDuration(t, "seal-one-item-commit-at-800-items", a, 2, 50*time.Microsecond)
}
