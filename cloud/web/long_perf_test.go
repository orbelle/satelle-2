//go:build perf

package web_test

import (
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestThePagesOfALargeFactoryAnswerInTimeAC1(t *testing.T) {
	l := newLarge(t, manyEvents, manyStories)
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
	t.Logf("AC1: after a start the first page takes %s", first)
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
	t.Logf("AC1: the slowest page after the first takes %s", slowest)
}
