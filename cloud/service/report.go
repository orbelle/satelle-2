package service

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

var bounds = []float64{0.01, 0.05, 0.25, 1, 5, 30}

type Report struct {
	name     string
	mu       sync.Mutex
	requests map[answered]uint64
	routes   map[string]*route
	calls    map[call]*route
}

type call struct{ tool, outcome string }

type answered struct {
	route  string
	status int
}

type route struct {
	within   []uint64
	count    uint64
	seconds  float64
	errors   uint64
	database use
}

type use struct {
	statements uint64
	rows       uint64
	seconds    float64
	errors     uint64
}

func NewReport(name string) *Report {
	return &Report{name: name, requests: map[answered]uint64{}, routes: map[string]*route{}, calls: map[call]*route{}}
}

type request struct {
	mu  sync.Mutex
	use use
}

type requestKey struct{}

type statementKey struct{}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = cmp.Or(w.status, status)
	w.ResponseWriter.WriteHeader(status)
}

func (r *Report) Watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		began := time.Now()
		held := &request{}
		req = req.WithContext(context.WithValue(req.Context(), requestKey{}, held))
		out := &statusWriter{ResponseWriter: w}
		defer func() {
			held.mu.Lock()
			defer held.mu.Unlock()
			r.add(cmp.Or(req.Pattern, "other"), cmp.Or(out.status, http.StatusOK), time.Since(began).Seconds(), held.use)
		}()
		next.ServeHTTP(out, req)
	})
}

func (r *Report) add(name string, status int, seconds float64, database use) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[answered{name, status}]++
	r.at(name).done(status >= http.StatusInternalServerError, seconds, database)
}

func (r *Report) Task(ctx context.Context, name string, do func(context.Context) error) error {
	began := time.Now()
	held := &request{}
	err := do(context.WithValue(ctx, requestKey{}, held))
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at(name).done(err != nil, time.Since(began).Seconds(), held.use)
	return err
}

func (at *route) done(failed bool, seconds float64, database use) {
	at.took(seconds)
	if failed {
		at.errors++
	}
	at.database.add(database)
}

func (at *route) took(seconds float64) {
	at.count++
	at.seconds += seconds
	for i, bound := range bounds {
		if seconds <= bound {
			at.within[i]++
		}
	}
}

func (r *Report) Called(tool, outcome string, seconds float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := call{tool, outcome}
	if r.calls[k] == nil {
		r.calls[k] = &route{within: make([]uint64, len(bounds))}
	}
	r.calls[k].took(seconds)
}

func (r *Report) at(name string) *route {
	if r.routes[name] == nil {
		r.routes[name] = &route{within: make([]uint64, len(bounds))}
	}
	return r.routes[name]
}

func (u *use) add(more use) {
	u.statements += more.statements
	u.rows += more.rows
	u.seconds += more.seconds
	u.errors += more.errors
}

func (r *Report) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, statementKey{}, time.Now())
}

func (r *Report) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, end pgx.TraceQueryEndData) {
	began, _ := ctx.Value(statementKey{}).(time.Time)
	one := use{statements: 1, rows: uint64(end.CommandTag.RowsAffected()), seconds: time.Since(began).Seconds()}
	if end.Err != nil {
		one.errors = 1
	}
	if held, ok := ctx.Value(requestKey{}).(*request); ok {
		held.mu.Lock()
		defer held.mu.Unlock()
		held.use.add(one)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at("none").database.add(one)
}

func (r *Report) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	r.mu.Lock()
	defer r.mu.Unlock()
	family(w, "satelle_requests_total", "counter")
	for _, k := range slices.SortedFunc(maps.Keys(r.requests), func(a, b answered) int {
		return cmp.Or(strings.Compare(a.route, b.route), a.status-b.status)
	}) {
		fmt.Fprintf(w, "satelle_requests_total{service=%q,route=%q,status=\"%d\"} %d\n", r.name, k.route, k.status, r.requests[k])
	}
	names := slices.Sorted(maps.Keys(r.routes))
	family(w, "satelle_request_seconds", "histogram")
	for _, name := range names {
		r.routes[name].print(w, "satelle_request_seconds", fmt.Sprintf("service=%q,route=%q", r.name, name))
	}
	if len(r.calls) != 0 {
		family(w, "satelle_mcp_call_seconds", "histogram")
	}
	for _, k := range slices.SortedFunc(maps.Keys(r.calls), func(a, b call) int {
		return cmp.Or(strings.Compare(a.tool, b.tool), strings.Compare(a.outcome, b.outcome))
	}) {
		r.calls[k].print(w, "satelle_mcp_call_seconds", fmt.Sprintf("service=%q,tool=%q,outcome=%q", r.name, k.tool, k.outcome))
	}
	for _, f := range []struct {
		name string
		of   func(*route) float64
	}{
		{"satelle_request_errors_total", func(at *route) float64 { return float64(at.errors) }},
		{"satelle_database_statements_total", func(at *route) float64 { return float64(at.database.statements) }},
		{"satelle_database_rows_total", func(at *route) float64 { return float64(at.database.rows) }},
		{"satelle_database_seconds_total", func(at *route) float64 { return at.database.seconds }},
		{"satelle_database_errors_total", func(at *route) float64 { return float64(at.database.errors) }},
	} {
		family(w, f.name, "counter")
		for _, name := range names {
			fmt.Fprintf(w, "%s{service=%q,route=%q} %g\n", f.name, r.name, name, f.of(r.routes[name]))
		}
	}
}

func family(w io.Writer, name, kind string) { fmt.Fprintf(w, "# TYPE %s %s\n", name, kind) }

func (at *route) print(w io.Writer, name, labels string) {
	for i, bound := range bounds {
		fmt.Fprintf(w, "%s_bucket{%s,le=\"%g\"} %d\n", name, labels, bound, at.within[i])
	}
	fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n", name, labels, at.count)
	fmt.Fprintf(w, "%s_sum{%s} %g\n", name, labels, at.seconds)
	fmt.Fprintf(w, "%s_count{%s} %d\n", name, labels, at.count)
}
