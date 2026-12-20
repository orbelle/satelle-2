//go:build perf

package server_test

import (
	"runtime"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestStoryListAtTenThousandStoriesStartsAndAnswersFastAC9(t *testing.T) {
	data := appliedVolume(t)
	fixtureLedger(t, data, 10_000, 100_000)
	var e *env
	startup := perf.Span(func() { e = newEnv(t, data, nil) }).CPU
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	bobS := e.session(bob)
	timed := func(query string) time.Duration {
		return perf.Span(func() {
			if resp, _ := e.get(storiesPath+query, nil, bobS); resp.StatusCode != 200 {
				t.Fatalf("%s: %s", query, resp.Status)
			}
		}).Wall
	}
	perf.ReportDuration(t, "cpu-to-start-with-10000-stories", startup, 2, time.Second)
	perf.ReportDuration(t, "first-page", timed(""), 2, 50*time.Millisecond)
	perf.ReportDuration(t, "filtered-page", timed("?tag=ledger&state=parked&member=self&q=fixture"), 2, 50*time.Millisecond)
	perf.ReportBytes(t, "live-heap-with-the-snapshot-and-index", m.HeapAlloc, 1.5, 16<<20)
}
