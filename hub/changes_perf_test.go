//go:build perf

package hub

import (
	"net/http/httptest"
	"runtime"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func (g *grownHub) oneEventAllocation(t *testing.T, round int) uint64 {
	t.Helper()
	path := g.commitOne(t, round)
	var rec *httptest.ResponseRecorder
	runtime.GC()
	runtime.GC()
	cost := perf.Span(func() { rec = g.serve(t, path) })
	carriesOneEventOfChanges(t, rec)
	return cost.Bytes
}

func TestAC3TheHubAllocatesTheSameForAOneEventReadAt200And20000Items(t *testing.T) {
	small, large := growHub(t, 200), growHub(t, 20_000)
	var allocs [2][]float64
	for round := range 5 {
		for i, g := range []*grownHub{small, large} {
			allocs[i] = append(allocs[i], float64(g.oneEventAllocation(t, round)))
		}
	}
	alloc := [2]float64{slices.Min(allocs[0]), slices.Min(allocs[1])}
	perf.ReportBytes(t, "allocated-per-one-event-read-at-200-items", uint64(alloc[0]), 1.5, 16<<10)
	perf.ReportBytes(t, "allocated-per-one-event-read-at-20000-items", uint64(alloc[1]), 1.5, 16<<10)
	if !within(alloc[0], alloc[1], 0.10) {
		t.Fatalf("AC3: the hub allocated %.0f bytes at 200 items and %.0f at 20000", alloc[0], alloc[1])
	}
}
