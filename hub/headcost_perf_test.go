//go:build perf

package hub

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

// AC2: a new head costs the hub the same at 5,000 and at 50,000 events: the
// history-derived sets (Pinned, ActiveSet, waiting deferrals) are advanced
// by the events the head appended, and the active fold is built and encoded
// once per head.
func TestAC2TheHubsCostPerHeadIsFlatFrom5000To50000Events(t *testing.T) {
	small, large := growHistoryHub(t, 800, 5_000), growHistoryHub(t, 800, 50_000)
	small.headRound(t, 0)
	large.headRound(t, 0)
	const rounds, n = 3, 30
	var c [2]perf.Cost
	for r := range rounds {
		for i, g := range []*grownHub{small, large} {
			cost := perf.Measure(n, func(k int) { g.headRound(t, 1+r*n+k) })
			if r == 0 {
				c[i] = cost
				continue
			}
			c[i] = perf.Best(c[i], cost)
		}
	}
	perf.ReportDuration(t, "cpu-per-head-at-5000-events", c[0].CPU, 2.5, time.Millisecond)
	perf.ReportDuration(t, "cpu-per-head-at-50000-events", c[1].CPU, 2.5, time.Millisecond)
	perf.ReportBytes(t, "allocated-per-head-at-50000-events", c[1].Bytes, 1.5, 256<<10)
	if c[1].CPU > c[0].CPU*5/4+time.Millisecond {
		t.Fatalf("AC2: a head costs %v of CPU at 50000 events and %v at 5000", c[1].CPU, c[0].CPU)
	}
	if c[1].Bytes > c[0].Bytes*5/4+64<<10 {
		t.Fatalf("AC2: a head allocates %d bytes at 50000 events and %d at 5000", c[1].Bytes, c[0].Bytes)
	}
}
