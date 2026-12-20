package metrics

import (
	"math"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestAC3RequestRateAndLatencyByRouteOverFiveAndSixtyMinutes(t *testing.T) {
	clock := time.Date(2026, 12, 20, 9, 30, 30, 0, time.UTC)
	m := New(nil, false, 0, 0)
	m.started = clock.Add(-2 * time.Hour)
	at := func(ago time.Duration, route string, total time.Duration) {
		m.Now = func() time.Time { return clock.Add(-ago) }
		m.finish(route, 200, Steps{Total: total})
	}
	at(61*time.Minute, "GET /v1/snapshot", 9*time.Second)
	at(30*time.Minute, "GET /v1/snapshot", time.Second)
	at(30*time.Minute, "GET /v1/snapshot", 3*time.Second)
	for range 3 {
		at(2*time.Minute, "GET /v1/snapshot", 10*time.Millisecond)
	}
	at(time.Minute, "POST /v1/command", 200*time.Millisecond)
	m.Now = func() time.Time { return clock }

	five := m.Recent(5 * time.Minute)
	if len(five) != 2 || five[0].Route != "GET /v1/snapshot" || five[1].Route != "POST /v1/command" {
		t.Fatalf("AC3: last 5 minutes %+v", five)
	}
	if s := five[0]; s.Requests != 3 || !near(s.PerSecond, 3.0/300) || !near(s.MeanSeconds, 0.01) || !near(s.P95Seconds, 0.01) || !near(s.MaxSeconds, 0.01) {
		t.Errorf("AC3: snapshot over 5 minutes %+v", s)
	}
	if c := five[1]; c.Requests != 1 || !near(c.MeanSeconds, 0.2) || !near(c.P95Seconds, 0.2) {
		t.Errorf("AC3: command over 5 minutes %+v", c)
	}
	sixty := m.Recent(time.Hour)
	if len(sixty) != 2 {
		t.Fatalf("AC3: last 60 minutes %+v", sixty)
	}
	if s := sixty[0]; s.Requests != 5 || !near(s.PerSecond, 5.0/3600) || !near(s.MeanSeconds, 4.03/5) || !near(s.P95Seconds, 3) || !near(s.MaxSeconds, 3) {
		t.Errorf("AC3: snapshot over 60 minutes %+v: the request 61 minutes ago is outside it", s)
	}
}

func TestAC3RateOverAWindowLongerThanTheProcess(t *testing.T) {
	clock := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	m := New(nil, false, 0, 0)
	m.started = clock.Add(-2 * time.Minute)
	m.Now = func() time.Time { return clock }
	for range 12 {
		m.finish("GET /v1/snapshot", 200, Steps{Total: time.Millisecond})
	}
	if r := m.Recent(time.Hour); len(r) != 1 || !near(r[0].PerSecond, 12.0/120) {
		t.Errorf("AC3: a process up 2 minutes rates 12 requests as %+v", r)
	}
}

func TestAC3WindowReusesAStaleMinute(t *testing.T) {
	clock := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	m := New(nil, false, 0, 0)
	m.started = clock.Add(-3 * time.Hour)
	m.Now = func() time.Time { return clock.Add(-time.Hour) }
	m.finish("GET /v1/snapshot", 200, Steps{Total: time.Second})
	m.Now = func() time.Time { return clock }
	m.finish("GET /v1/snapshot", 200, Steps{Total: time.Millisecond})
	if r := m.Recent(time.Hour); len(r) != 1 || r[0].Requests != 1 || !near(r[0].MaxSeconds, 0.001) {
		t.Errorf("AC3: the minute an hour ago leaks into the window: %+v", r)
	}
}
