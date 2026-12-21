package metrics

import (
	"net/http"
	"slices"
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

const UnmatchedRoute = "unmatched"

var v1Roots = []string{"blobs", "command", "diagnostics", "events", "grants", "hub", "info", "init", "invitations",
	"items", "members", "observations", "seed", "snapshot", "whoami"}

func prefixed(pattern string) string {
	if pattern == "/f/" {
		return "/f/{factory}"
	}
	return pattern
}

func served(r *http.Request, route, name string) string {
	pattern := r.Pattern
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	switch {
	case pattern == "":
		return UnmatchedRoute
	case pattern == "/v1/":
		root, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
		if !slices.Contains(v1Roots, root) {
			return UnmatchedRoute
		}
	case strings.HasSuffix(pattern, "/"):
		route, _, _ = strings.Cut(route, " ")
		route += " " + prefixed(pattern)
	}
	if name != "" {
		route += " " + name
	}
	return route
}

type Steps struct {
	Total, Load, Commit, Postgres, Held time.Duration
	CPU, GC                             time.Duration
	Outcome, Refusal                    string
	Statements                          int
	Written                             int64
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
		share, background, backgroundGC := process.begin(trace)
		m.recent.background(m.now(), background, backgroundGC)
		rec := &statusWriter{ResponseWriter: w}
		start := time.Now()
		var cpu, gc time.Duration
		func() {
			defer func() { cpu, gc = process.end(share) }()
			next.ServeHTTP(rec, r)
		}()
		total := time.Since(start)
		status := rec.code()
		route = served(r, route, trace.Named())
		m.finish(route, status, Steps{Statements: trace.Statements(), Written: trace.Written(), Total: total, Load: trace.Spent(reqtrace.Load), Commit: trace.Spent(reqtrace.Commit),
			Postgres: trace.Spent(reqtrace.Postgres), Held: trace.Spent(reqtrace.Held), CPU: cpu, GC: gc, Outcome: trace.Outcome(),
			Refusal: trace.Refusal(), outside: trace.PostgresOutside()})
	})
}

func (m *Metrics) finish(route string, status int, s Steps) {
	label, h := m.route(route)
	h.observe(s.Total.Seconds())
	m.spend(label, s)
	m.addCost(label, s.Statements, s.Written)
	now := m.now()
	m.recent.observe(now, label, s.Total.Seconds(), s.CPU, s.GC)
	if s.Outcome != "" {
		m.recent.command(now, s.Outcome)
	}
	m.rolling.observe(now, label, status, s)
	if m.Log == nil {
		return
	}
	outcome := ""
	if s.Outcome != "" {
		outcome = " outcome=" + s.Outcome
	}
	m.Log.Printf("INFO request route=%q status=%d total=%s cpu=%s gc_cpu=%s load=%s commit=%s postgres=%s held=%s%s",
		route, status, round(s.Total), round(s.CPU), round(s.GC), round(s.Load), round(s.Commit), round(s.Postgres), round(s.Held), outcome)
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

func (w *statusWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}
