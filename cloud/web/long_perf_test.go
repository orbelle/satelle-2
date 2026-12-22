//go:build perf

package web_test

import (
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/perf"
)

func TestThePagesOfALargeFactoryAnswerInTimeAC1(t *testing.T) {
	l := newLarge(t)
	best := func(path string, before func()) time.Duration {
		t.Helper()
		least := time.Hour
		for range 3 {
			before()
			began := time.Now()
			got := l.fetch(path, "")
			least = min(least, time.Since(began))
			if got.status != http.StatusOK {
				t.Fatalf("AC1: %s answers %d", path, got.status)
			}
		}
		return least
	}
	first := best("/f/north/", l.restart)
	perf.ReportDuration(t, "first-page-after-a-start", first, 2, 500*time.Millisecond)
	if first > 2*time.Second {
		t.Errorf("AC1: after a start the first page takes %s", first)
	}
	var slowest time.Duration
	for _, path := range slices.Sorted(maps.Keys(routes)) {
		took := best(path, func() {})
		slowest = max(slowest, took)
		if took > 100*time.Millisecond {
			t.Errorf("AC1: %s takes %s", path, took)
		}
	}
	perf.ReportDuration(t, "slowest-page-after-the-first", slowest, 2, 20*time.Millisecond)
}
