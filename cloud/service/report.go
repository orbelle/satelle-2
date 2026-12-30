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
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	KindPage    = "page"
	KindMachine = "machine"
	KindMCP     = "mcp"
	KindPublic  = "public"
	KindService = "service"
	KindSlack   = "slack"
)

var bounds = []float64{0.01, 0.05, 0.25, 1, 5, 30}

type Report struct {
	name     string
	mu       sync.Mutex
	requests map[answered]uint64
	routes   map[place]*route
	calls    map[call]*route
	folded   uint64
	shown    map[string]uint64
}

type call struct{ tool, outcome string }

type place struct{ route, kind string }

func (p place) compare(o place) int {
	return cmp.Or(strings.Compare(p.route, o.route), strings.Compare(p.kind, o.kind))
}

func (p place) labels(service string) string {
	return fmt.Sprintf("service=%q,route=%q,kind=%q", service, p.route, p.kind)
}

type answered struct {
	place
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
	return &Report{name: name, requests: map[answered]uint64{}, routes: map[place]*route{}, calls: map[call]*route{}, shown: map[string]uint64{}}
}

type request struct {
	mu   sync.Mutex
	kind string
	use  use

	under *place
}

type requestKey struct{}

type statementKey struct{}

func Mark(ctx context.Context, kind string) {
	if held, ok := ctx.Value(requestKey{}).(*request); ok {
		held.mu.Lock()
		defer held.mu.Unlock()
		held.kind = kind
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = cmp.Or(w.status, status)
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (r *Report) Watch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		began := time.Now()
		held := &request{kind: KindService}
		req = req.WithContext(context.WithValue(req.Context(), requestKey{}, held))
		out := &statusWriter{ResponseWriter: w}
		defer func() {
			held.mu.Lock()
			defer held.mu.Unlock()
			r.add(place{cmp.Or(req.Pattern, "other"), held.kind}, cmp.Or(out.status, http.StatusOK), time.Since(began).Seconds(), held.use)
		}()
		next.ServeHTTP(out, req)
	})
}

func (r *Report) add(at place, status int, seconds float64, database use) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[answered{at, status}]++
	r.at(at).done(status >= http.StatusInternalServerError, seconds, database)
}

func (r *Report) Task(ctx context.Context, kind, name string, do func(context.Context) error) error {
	began := time.Now()
	held := &request{}
	err := do(context.WithValue(ctx, requestKey{}, held))
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at(place{name, kind}).done(err != nil, time.Since(began).Seconds(), held.use)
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

func (r *Report) Under(ctx context.Context, kind, name string) context.Context {
	return context.WithValue(ctx, requestKey{}, &request{under: &place{name, kind}})
}

func (r *Report) Folded(events int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.folded += uint64(events)
}

func (r *Report) Shown(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shown[why]++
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

func (r *Report) at(p place) *route {
	if r.routes[p] == nil {
		r.routes[p] = &route{within: make([]uint64, len(bounds))}
	}
	return r.routes[p]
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
	one := used(end.CommandTag, end.Err)
	one.seconds = time.Since(began).Seconds()
	r.uses(ctx, one)
}

func (r *Report) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return context.WithValue(ctx, statementKey{}, &batch{began: time.Now()})
}

func (r *Report) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, one pgx.TraceBatchQueryData) {
	if b, ok := ctx.Value(statementKey{}).(*batch); ok {
		b.use.add(used(one.CommandTag, one.Err))
	}
}

func (r *Report) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, end pgx.TraceBatchEndData) {
	b, ok := ctx.Value(statementKey{}).(*batch)
	if !ok {
		return
	}
	if end.Err != nil && b.use.errors == 0 {
		b.use.errors = 1
	}
	b.use.seconds = time.Since(b.began).Seconds()
	r.uses(ctx, b.use)
}

type batch struct {
	began time.Time
	use   use
}

func used(tag pgconn.CommandTag, err error) use {
	one := use{statements: 1, rows: uint64(tag.RowsAffected())}
	if err != nil {
		one.errors = 1
	}
	return one
}

func (r *Report) uses(ctx context.Context, one use) {
	at, held := place{"none", KindService}, (*request)(nil)
	if held, _ = ctx.Value(requestKey{}).(*request); held != nil && held.under == nil {
		held.mu.Lock()
		defer held.mu.Unlock()
		held.use.add(one)
		return
	}
	if held != nil {
		at = *held.under
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at(at).database.add(one)
}

func (r *Report) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	io.WriteString(w, r.figures())
}

func (r *Report) figures() string {
	w := &strings.Builder{}
	r.mu.Lock()
	defer r.mu.Unlock()
	family(w, "satelle_requests_total", "counter")
	for _, k := range slices.SortedFunc(maps.Keys(r.requests), func(a, b answered) int {
		return cmp.Or(a.compare(b.place), a.status-b.status)
	}) {
		fmt.Fprintf(w, "satelle_requests_total{%s,status=\"%d\"} %d\n", k.labels(r.name), k.status, r.requests[k])
	}
	places := slices.SortedFunc(maps.Keys(r.routes), place.compare)
	family(w, "satelle_request_seconds", "histogram")
	for _, p := range places {
		r.routes[p].print(w, "satelle_request_seconds", p.labels(r.name))
	}
	if len(r.calls) != 0 {
		family(w, "satelle_mcp_call_seconds", "histogram")
	}
	for _, k := range slices.SortedFunc(maps.Keys(r.calls), func(a, b call) int {
		return cmp.Or(strings.Compare(a.tool, b.tool), strings.Compare(a.outcome, b.outcome))
	}) {
		r.calls[k].print(w, "satelle_mcp_call_seconds", fmt.Sprintf("service=%q,tool=%q,outcome=%q", r.name, k.tool, k.outcome))
	}
	if r.folded != 0 {
		family(w, "satelle_state_events_total", "counter")
		fmt.Fprintf(w, "satelle_state_events_total{service=%q} %d\n", r.name, r.folded)
	}
	if len(r.shown) != 0 {
		family(w, "satelle_state_shown_total", "counter")
	}
	for _, why := range slices.Sorted(maps.Keys(r.shown)) {
		fmt.Fprintf(w, "satelle_state_shown_total{service=%q,why=%q} %d\n", r.name, why, r.shown[why])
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
		for _, p := range places {
			fmt.Fprintf(w, "%s{%s} %g\n", f.name, p.labels(r.name), f.of(r.routes[p]))
		}
	}
	return w.String()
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
