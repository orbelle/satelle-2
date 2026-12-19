//go:build !race

package server_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

func TestStoryListAtTenThousandStoriesAC9(t *testing.T) {
	data := appliedVolume(t)
	fixtureLedger(t, data, 10_000, 100_000)
	began := time.Now()
	e := newEnv(t, data, nil)
	startup := time.Since(began)
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	bobS := e.session(bob)
	timed := func(query string) (time.Duration, string) {
		start := time.Now()
		resp, body := e.get(storiesPath+query, nil, bobS)
		took := time.Since(start)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", query, resp.Status)
		}
		return took, body
	}
	first, body := timed("")
	if !strings.Contains(body, "rel=\"next\"") || strings.Count(body, "<tr><td><a href=") != frame.DefaultLimit {
		t.Errorf("AC9: the first page does not show %d rows and a next link", frame.DefaultLimit)
	}
	filtered, body := timed("?tag=ledger&state=parked&member=self&q=fixture")
	if !strings.Contains(body, "<tr><td><a href=") {
		t.Errorf("AC9: the filtered page is empty:\n%s", body)
	}
	t.Logf("AC9: 10000 stories, 100000 events: snapshot verified and index built at start in %s; first page %s, filtered page %s; live heap with the snapshot and index %.1f MiB",
		startup.Round(time.Millisecond), first.Round(time.Microsecond), filtered.Round(time.Microsecond), float64(m.HeapAlloc)/(1<<20))
	if startup > 5*time.Second {
		t.Errorf("AC9: start took %s", startup)
	}
	if first > 200*time.Millisecond || filtered > 200*time.Millisecond {
		t.Errorf("AC9: first page %s, filtered page %s", first, filtered)
	}
	if !strings.Contains(e.logs.String(), "story index built in") {
		t.Errorf("AC9: the server did not build the index at start:\n%s", e.logs.String())
	}
}
