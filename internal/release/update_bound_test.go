//go:build !race

package release

import (
	"context"
	"testing"
	"time"
)

func TestAC7CachedWaitsAtMostTwoSecondsAndCaches(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	srv, asked := fixtureServer(t, nil, "", 0)
	src := Source{Base: srv.URL + "/releases"}
	now := time.Now()
	if c := src.Cached(context.Background(), false, now); c.Latest != "" || asked.Load() != 0 {
		t.Fatalf("AC7: a cache-only read asked the network: %+v", c)
	}
	if c := src.Cached(context.Background(), true, now); c.Latest != "2.1.7" || asked.Load() != 1 {
		t.Fatalf("AC7: first check %+v", c)
	}
	if c := src.Cached(context.Background(), true, now.Add(time.Minute)); c.Latest != "2.1.7" || asked.Load() != 1 {
		t.Fatalf("AC7: a fresh cache was not used: %+v", c)
	}
	if c := src.Cached(context.Background(), true, now.Add(2*CheckAge)); c.Latest != "2.1.7" || asked.Load() != 2 {
		t.Fatalf("AC7: a stale cache was not refreshed: %+v", c)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	slow, _ := fixtureServer(t, nil, "", time.Minute)
	slowSrc := Source{Base: slow.URL + "/releases"}
	start := time.Now()
	c := slowSrc.Cached(context.Background(), true, start)
	if took := time.Since(start); took > CheckWait+3*time.Second || c.Error == "" || c.Latest != "" {
		t.Fatalf("AC7: a host that does not answer held the check %s: %+v", took, c)
	}
	start = time.Now()
	if c := slowSrc.Cached(context.Background(), true, start); time.Since(start) > 100*time.Millisecond || c.Error == "" {
		t.Fatalf("AC7: a failed check was not cached: %+v", c)
	}
}
