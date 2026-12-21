package metrics

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

func burn(d time.Duration) {
	start := processCPU()
	x := 0
	for processCPU()-start < d {
		for i := range 10000 {
			x += i
		}
	}
	_ = x
}

func TestMetricsListenerServesPprofAC1(t *testing.T) {
	h := New(nil, false, 0, 0).Handler()
	for path, want := range map[string]string{
		"/debug/pprof/":                  "goroutine",
		"/debug/pprof/heap?debug=1":      "heap profile",
		"/debug/pprof/goroutine?debug=1": "goroutine profile",
		"/debug/pprof/cmdline":           "",
		"/metrics":                       "satelle_request_cpu_seconds_total",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("AC1: GET %s on the metrics listener: %d %.200q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestEveryRouteLogsOneLineWithItsCPUAC2(t *testing.T) {
	var logs bytes.Buffer
	m := New(log.New(&logs, "", 0), false, 0, 0)
	mux := http.NewServeMux()
	work := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if name != "" {
				reqtrace.Name(name)
			}
			burn(5 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}
	}
	mux.Handle("/v1/", work(""))
	mux.Handle("/mcp", work("get_item"))
	mux.Handle("/f/", work(""))
	mux.Handle("GET /healthz", work(""))
	mux.Handle("/oauth/token", work(""))
	mux.Handle("GET /static/", work(""))
	h := m.Requests(mux)
	for _, c := range []struct{ method, path, route string }{
		{"GET", "/v1/snapshot", "GET /v1/snapshot"},
		{"POST", "/mcp", "POST /mcp get_item"},
		{"GET", "/f/home/stories", "GET /f/{factory}"},
		{"GET", "/static/app.0123abcd.css", "GET /static/"},
		{"POST", "/oauth/token", "POST /oauth/token"},
		{"GET", "/healthz", "GET /healthz"},
		{"GET", "/wp-admin/setup.php", UnmatchedRoute},
		{"GET", "/v1/wp-admin", UnmatchedRoute},
	} {
		logs.Reset()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c.method, c.path, nil))
		lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
		if len(lines) != 1 {
			t.Errorf("AC2: %s %s logged %d lines: %q", c.method, c.path, len(lines), lines)
			continue
		}
		match := regexp.MustCompile(`^INFO request route="([^"]+)" status=(\d+) total=(\S+) cpu=(\S+) gc_cpu=(\S+) `).FindStringSubmatch(lines[0])
		if match == nil || match[1] != c.route {
			t.Errorf("AC2: %s %s logged %q, want route %q with status, total, cpu and gc_cpu", c.method, c.path, lines[0], c.route)
			continue
		}
		cpu, err := time.ParseDuration(match[4])
		if c.route != UnmatchedRoute && (err != nil || cpu < 4*time.Millisecond) {
			t.Errorf("AC2: %s spent 5ms of CPU, logged cpu=%s", c.route, match[4])
		}
	}
}

func TestAccountantSplitsTheProcessCPUAmongRequestsInFlightAC4(t *testing.T) {
	a := newAccountant()
	start, idle := a.cpu, a.background
	first, _, _ := a.begin(&reqtrace.Trace{})
	burn(10 * time.Millisecond)
	second, _, _ := a.begin(&reqtrace.Trace{})
	burn(20 * time.Millisecond)
	secondCPU, _ := a.end(second)
	firstCPU, _ := a.end(first)
	burn(5 * time.Millisecond)
	a.mu.Lock()
	a.settle()
	total, background := a.cpu-start, a.background-idle
	a.mu.Unlock()
	sum := firstCPU + secondCPU + background
	if diff := total - sum; diff < 0 || diff > time.Microsecond {
		t.Errorf("AC4: shares %s and %s and background %s sum to %s, the process spent %s", firstCPU, secondCPU, background, sum, total)
	}
	if firstCPU < 18*time.Millisecond || secondCPU < 8*time.Millisecond || background < 4*time.Millisecond {
		t.Errorf("AC4: the first request alone then both shared 30ms, then 5ms with none: %s, %s, background %s", firstCPU, secondCPU, background)
	}
}

func TestAWaitingRequestTakesNoShareWhileAnotherWorksAC4(t *testing.T) {
	a := newAccountant()
	done := make(chan time.Duration)
	waiting := make(chan struct{})
	release := make(chan struct{})
	go func() {
		trace, end := reqtrace.Begin()
		defer end()
		s, _, _ := a.begin(trace)
		stop := reqtrace.Time(reqtrace.Held)
		close(waiting)
		<-release
		stop()
		cpu, _ := a.end(s)
		done <- cpu
	}()
	<-waiting
	trace, end := reqtrace.Begin()
	defer end()
	s, _, _ := a.begin(trace)
	burn(20 * time.Millisecond)
	work, _ := a.end(s)
	close(release)
	held := <-done
	if work < 15*time.Millisecond || held > 5*time.Millisecond {
		t.Errorf("AC4: the working request spent %s, the long poll that waited %s", work, held)
	}
}

func TestUsageOverFiveAndSixtyMinutesAC3(t *testing.T) {
	clock := time.Date(2026, 12, 21, 4, 40, 30, 0, time.UTC)
	m := New(log.New(io.Discard, "", 0), false, 0, 0)
	m.started = clock.Add(-2 * time.Hour)
	at := func(ago time.Duration) { m.Now = func() time.Time { return clock.Add(-ago) } }
	at(30 * time.Minute)
	m.finish("POST /mcp get_item", 200, Steps{Total: time.Second, CPU: 900 * time.Millisecond, GC: 300 * time.Millisecond})
	m.recent.background(m.now(), 2*time.Second, 500*time.Millisecond)
	at(2 * time.Minute)
	m.finish("POST /v1/command", 200, Steps{Total: time.Second, CPU: 100 * time.Millisecond, GC: 10 * time.Millisecond, Outcome: reqtrace.Committed})
	m.finish("POST /v1/command", 409, Steps{Total: time.Second, CPU: 50 * time.Millisecond, Outcome: reqtrace.Refused})
	m.finish("POST /v1/command", 503, Steps{Total: time.Second, Outcome: reqtrace.Shed})
	m.finish("POST /v1/command", 200, Steps{Total: time.Second, Outcome: reqtrace.Noop})
	m.finish("GET /f/home", 200, Steps{Total: time.Second, CPU: 20 * time.Millisecond})
	m.recent.background(m.now(), time.Second, 0)
	m.Now = func() time.Time { return clock }

	five := m.Recent(5 * time.Minute)
	if len(five) != 2 || five[0].Route != "GET /f/home" || !near(five[0].CPUSeconds, 0.02) || five[1].Requests != 4 || !near(five[1].CPUSeconds, 0.15) || !near(five[1].GCSeconds, 0.01) {
		t.Errorf("AC3: routes over 5 minutes %+v", five)
	}
	u := m.Usage(5 * time.Minute)
	if !near(u.RequestCPUSeconds, 0.17) || !near(u.BackgroundCPUSeconds, 1) || !near(u.CPUSeconds, 1.17) || !near(u.GCCPUSeconds, 0.01) {
		t.Errorf("AC3: usage over 5 minutes %+v", u)
	}
	want := map[string]uint64{reqtrace.Committed: 1, reqtrace.Refused: 1, reqtrace.Shed: 1, reqtrace.Noop: 1, reqtrace.Unavailable: 0}
	for o, n := range want {
		if got, ok := u.Commands[o]; !ok || got != n {
			t.Errorf("AC3: %d commands %s over 5 minutes, want %d: %v", got, o, n, u.Commands)
		}
	}
	sixty := m.Usage(time.Hour)
	if !near(sixty.RequestCPUSeconds, 1.07) || !near(sixty.BackgroundCPUSeconds, 3) || !near(sixty.GCCPUSeconds, 0.81) {
		t.Errorf("AC3: usage over 60 minutes %+v", sixty)
	}
	if routes := m.Recent(time.Hour); len(routes) != 3 || routes[1].Route != "POST /mcp get_item" || !near(routes[1].CPUSeconds, 0.9) || !near(routes[1].GCSeconds, 0.3) {
		t.Errorf("AC3: routes over 60 minutes %+v", routes)
	}
	var out bytes.Buffer
	m.Write(&out)
	for _, want := range []string{
		`satelle_request_cpu_seconds_total{route="POST /mcp get_item"} 0.9`,
		`satelle_request_gc_cpu_seconds_total{route="POST /mcp get_item"} 0.3`,
		`satelle_commands_total{outcome="shed"} 1`,
		"# TYPE satelle_process_cpu_seconds_total counter",
		"# TYPE satelle_go_heap_in_use_bytes gauge",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC3: no %q in /metrics", want)
		}
	}
	if h := ReadHeap(); h.InUseBytes == 0 || h.InUseBytes < h.ObjectsBytes {
		t.Errorf("AC3: heap %+v", h)
	}
}

func TestProbedPathsAddNoRoutesAC3(t *testing.T) {
	m := New(nil, false, 0, 0)
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusFound) }
	mux.HandleFunc("/v1/", ok)
	mux.HandleFunc("/f/", ok)
	mux.HandleFunc("GET /static/", ok)
	mux.HandleFunc("/oauth/token", ok)
	h := m.Requests(mux)
	for i := range 2 * maxRoutes {
		for _, path := range []string{"/f/probe%d/x", "/static/probe%d.js", "/v1/probe%d", "/probe%d"} {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", fmt.Sprintf(path, i), nil))
		}
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/snapshot", nil))
	want := []string{"GET /f/{factory}", "GET /static/", "GET /v1/snapshot", UnmatchedRoute}
	if got := slices.Sorted(maps.Keys(m.routes)); !slices.Equal(got, want) {
		t.Errorf("AC3: probed paths made the routes %q, want %q", got, want)
	}
}
