package metrics

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

const LongPollRoute = "GET /v1/events?wait"

func Route(r *http.Request) string {
	method := r.Method
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
	default:
		method = "OTHER"
	}
	segments := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
	path := "/" + strings.Join(segments[:min(2, len(segments))], "/")
	route := method + " " + path
	if route == "GET /v1/events" && longPoll(r) {
		return LongPollRoute
	}
	return route
}

func longPoll(r *http.Request) bool {
	seconds, err := strconv.Atoi(strings.TrimSuffix(r.URL.Query().Get("wait"), "s"))
	return err == nil && seconds > 0
}

type Steps struct {
	Total, Load, Commit, Postgres, Held time.Duration
	CPU, GC                             time.Duration
	Outcome, Refusal                    string
	outside                             time.Duration
}

func (s Steps) Work() time.Duration { return s.Total - s.Held }

func (s Steps) Longest() (string, time.Duration) {
	serve := s.Work() - s.Load - s.Commit - s.outside
	name, longest := "serve", max(serve, 0)
	for _, step := range []struct {
		name string
		d    time.Duration
	}{{"load", s.Load}, {"commit", s.Commit}, {"postgres", s.outside}} {
		if step.d > longest {
			name, longest = step.name, step.d
		}
	}
	return name, longest
}

func (m *Metrics) Requests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := Route(r)
		if route == LongPollRoute {
			m.polls.Add(1)
			defer m.polls.Add(-1)
		}
		trace, end := reqtrace.Begin()
		defer end()
		share, _, _ := process.begin(trace)
		rec := &statusWriter{ResponseWriter: w}
		start := time.Now()
		var cpu, gc time.Duration
		func() {
			defer func() { cpu, gc = process.end(share) }()
			next.ServeHTTP(rec, r)
		}()
		total := time.Since(start)
		m.finish(route, rec.code(), Steps{Total: total, Load: trace.Spent(reqtrace.Load), Commit: trace.Spent(reqtrace.Commit),
			Postgres: trace.Spent(reqtrace.Postgres), Held: trace.Spent(reqtrace.Held), CPU: cpu, GC: gc,
			Outcome: trace.Outcome(), Refusal: trace.Refusal(), outside: trace.PostgresOutside()})
	})
}

func (m *Metrics) finish(route string, status int, s Steps) {
	label, h := m.route(route)
	h.observe(s.Total.Seconds())
	now := m.now()
	m.recent.observe(now, label, s.Total.Seconds())
	m.rolling.observe(now, label, status, s)
	if m.Log == nil {
		return
	}
	slow := s.Work() > m.Slow
	if slow || m.Debug {
		level := "DEBUG"
		if slow {
			level = "INFO"
		}
		m.Log.Printf("%s request route=%q status=%d total=%s load=%s commit=%s postgres=%s held=%s",
			level, route, status, round(s.Total), round(s.Load), round(s.Commit), round(s.Postgres), round(s.Held))
	}
	if s.Work() > m.Warn {
		step, d := s.Longest()
		m.Log.Printf("WARN slow request route=%q total=%s: the longest step was %s (%s)", route, round(s.Total), step, round(d))
	}
}

func round(d time.Duration) time.Duration { return d.Round(time.Microsecond) }

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}
