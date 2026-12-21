package metrics

import (
	"cmp"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"net/http/pprof"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

const (
	DefaultSlow = time.Second
	DefaultWarn = 5 * time.Second
	maxRoutes   = 1024
	otherRoute  = "other"
)

var LatencyBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

type Metrics struct {
	Log   *log.Logger
	Debug bool
	Slow  time.Duration
	Warn  time.Duration
	Now   func() time.Time

	started    time.Time
	recent     window
	rolling    rolling
	mu         sync.Mutex
	routes     map[string]*histogram
	load       *histogram
	commit     *histogram
	stateBytes atomic.Int64
	polls      atomic.Int64
	mismatches map[mismatchKey]int64 // by factory and kind, under mu
	spent      map[string]*spent
	commands   map[string]uint64
	costs      map[string]*RouteCost
}

type spent struct{ cpu, gc float64 }

func (m *Metrics) spend(route string, s Steps) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.spent == nil {
		m.spent, m.commands = map[string]*spent{}, map[string]uint64{}
	}
	sp, ok := m.spent[route]
	if !ok {
		sp = &spent{}
		m.spent[route] = sp
	}
	sp.cpu += s.CPU.Seconds()
	sp.gc += s.GC.Seconds()
	if s.Outcome != "" {
		m.commands[s.Outcome]++
	}
}

type RouteCost struct {
	Requests   uint64
	Statements uint64
	Written    uint64
}

func (m *Metrics) addCost(route string, statements int, written int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.costs == nil {
		m.costs = map[string]*RouteCost{}
	}
	c, ok := m.costs[route]
	if !ok {
		c = &RouteCost{}
		m.costs[route] = c
	}
	c.Requests++
	c.Statements += uint64(max(statements, 0))
	c.Written += uint64(max(written, 0))
}

func (m *Metrics) Cost(route string) RouteCost {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.costs[route]; ok {
		return *c
	}
	return RouteCost{}
}

func New(logger *log.Logger, debug bool, slow, warn time.Duration) *Metrics {
	if slow <= 0 {
		slow = DefaultSlow
	}
	if warn <= 0 {
		warn = DefaultWarn
	}
	return &Metrics{Log: logger, Debug: debug, Slow: slow, Warn: warn, started: time.Now(),
		routes: map[string]*histogram{}, costs: map[string]*RouteCost{}, load: newHistogram(LatencyBuckets), commit: newHistogram(LatencyBuckets)}
}

func (m *Metrics) ObserveLoad(d time.Duration)   { m.load.observe(d.Seconds()) }
func (m *Metrics) ObserveCommit(d time.Duration) { m.commit.observe(d.Seconds()) }
func (m *Metrics) SetStateBytes(n int64) {
	if n > 0 {
		m.stateBytes.Store(n)
	}
}

type mismatchKey struct{ factory, kind string }

// The kinds of audit mismatch: a commit the sampled whole-state audit
// refused, and a no-op command whose sampled held-state check refused it.
const (
	AuditCommit = "commit"
	AuditNoop   = "noop"
)

// AddAuditMismatches counts n more commands of factory the ledger's
// whole-state audit refused, of kind (AuditCommit or AuditNoop); above zero
// is a kernel bug to alert on.
func (m *Metrics) AddAuditMismatches(factory, kind string, n int64) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mismatches == nil {
		m.mismatches = map[mismatchKey]int64{}
	}
	m.mismatches[mismatchKey{factory, kind}] += n
}

// AuditMismatches is the count of refused commands of factory of kind.
func (m *Metrics) AuditMismatches(factory, kind string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mismatches[mismatchKey{factory, kind}]
}

func (m *Metrics) route(route string) (string, *histogram) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.routes[route]; ok {
		return route, h
	}
	if len(m.routes) >= maxRoutes {
		route = otherRoute
		if h, ok := m.routes[route]; ok {
			return route, h
		}
	}
	h := newHistogram(LatencyBuckets)
	m.routes[route] = h
	return route, h
}

func (m *Metrics) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		m.Write(w)
	})
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("POST /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	return mux
}

func (m *Metrics) Write(w io.Writer) {
	fmt.Fprintln(w, "# HELP satelle_request_duration_seconds Time to serve a request, by route.")
	fmt.Fprintln(w, "# TYPE satelle_request_duration_seconds histogram")
	m.mu.Lock()
	routes := make([]string, 0, len(m.routes))
	for r := range m.routes {
		routes = append(routes, r)
	}
	slices.Sort(routes)
	held := make([]*histogram, len(routes))
	for i, r := range routes {
		held[i] = m.routes[r]
	}
	m.mu.Unlock()
	for i, r := range routes {
		held[i].write(w, "satelle_request_duration_seconds", `route="`+escape(r)+`"`)
	}
	m.mu.Lock()
	costs := make([]RouteCost, len(routes))
	for i, r := range routes {
		if c, ok := m.costs[r]; ok {
			costs[i] = *c
		}
	}
	m.mu.Unlock()
	fmt.Fprintln(w, "# HELP satelle_postgres_statements_total Postgres statements a /v1 request sent, by route.")
	fmt.Fprintln(w, "# TYPE satelle_postgres_statements_total counter")
	for i, r := range routes {
		fmt.Fprintf(w, "satelle_postgres_statements_total{route=\"%s\"} %d\n", escape(r), costs[i].Statements)
	}
	fmt.Fprintln(w, "# HELP satelle_postgres_written_bytes_total Bytes of the arguments of the INSERT, UPDATE and DELETE statements a /v1 request sent, by route.")
	fmt.Fprintln(w, "# TYPE satelle_postgres_written_bytes_total counter")
	for i, r := range routes {
		fmt.Fprintf(w, "satelle_postgres_written_bytes_total{route=\"%s\"} %d\n", escape(r), costs[i].Written)
	}
	m.writeCPU(w)
	fmt.Fprintln(w, "# HELP satelle_ledger_load_duration_seconds Time to read and decode the ledger's head state and events from Postgres.")
	fmt.Fprintln(w, "# TYPE satelle_ledger_load_duration_seconds histogram")
	m.load.write(w, "satelle_ledger_load_duration_seconds", "")
	fmt.Fprintln(w, "# HELP satelle_ledger_commit_duration_seconds Time to encode and commit a transaction to the ledger in Postgres.")
	fmt.Fprintln(w, "# TYPE satelle_ledger_commit_duration_seconds histogram")
	m.commit.write(w, "satelle_ledger_commit_duration_seconds", "")
	fmt.Fprintln(w, "# HELP satelle_ledger_state_bytes Size of the folded state at the head, as last loaded or committed.")
	fmt.Fprintln(w, "# TYPE satelle_ledger_state_bytes gauge")
	fmt.Fprintf(w, "satelle_ledger_state_bytes %d\n", m.stateBytes.Load())
	fmt.Fprintln(w, "# HELP satelle_ledger_audit_mismatches_total Commands the sampled whole-state audit refused, by kind: commit (an item written without its transaction naming or marking it) or noop (a command that changed nothing left the held state changed). Alert above zero.")
	fmt.Fprintln(w, "# TYPE satelle_ledger_audit_mismatches_total counter")
	m.mu.Lock()
	mismatched := maps.Clone(m.mismatches)
	m.mu.Unlock()
	keys := slices.SortedFunc(maps.Keys(mismatched), func(a, b mismatchKey) int {
		return cmp.Or(strings.Compare(a.factory, b.factory), strings.Compare(a.kind, b.kind))
	})
	for _, k := range keys {
		fmt.Fprintf(w, "satelle_ledger_audit_mismatches_total{factory=\"%s\",kind=\"%s\"} %d\n", escape(k.factory), escape(k.kind), mismatched[k])
	}
	fmt.Fprintln(w, "# HELP satelle_long_polls_open Long polls (GET /v1/events with wait) open now.")
	fmt.Fprintln(w, "# TYPE satelle_long_polls_open gauge")
	fmt.Fprintf(w, "satelle_long_polls_open %d\n", m.polls.Load())
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/sched/pauses/total/gc:seconds"}}
	metrics.Read(samples)
	fmt.Fprintln(w, "# HELP satelle_go_heap_bytes Bytes of live and not yet swept heap objects.")
	fmt.Fprintln(w, "# TYPE satelle_go_heap_bytes gauge")
	var heap uint64
	if samples[0].Value.Kind() == metrics.KindUint64 {
		heap = samples[0].Value.Uint64()
	}
	fmt.Fprintf(w, "satelle_go_heap_bytes %d\n", heap)
	fmt.Fprintln(w, "# HELP satelle_go_gc_pause_seconds Stop-the-world pauses of the garbage collector.")
	fmt.Fprintln(w, "# TYPE satelle_go_gc_pause_seconds histogram")
	pauses := newHistogram(LatencyBuckets)
	if samples[1].Value.Kind() == metrics.KindFloat64Histogram {
		pauses.fold(samples[1].Value.Float64Histogram())
	}
	pauses.write(w, "satelle_go_gc_pause_seconds", "")
}

func (m *Metrics) writeCPU(w io.Writer) {
	m.mu.Lock()
	routes := slices.Sorted(maps.Keys(m.spent))
	held := make([]spent, len(routes))
	for i, r := range routes {
		held[i] = *m.spent[r]
	}
	commands := maps.Clone(m.commands)
	m.mu.Unlock()
	fmt.Fprintln(w, "# HELP satelle_request_cpu_seconds_total Process CPU spent while serving requests, by route: the process's CPU split evenly among the requests in flight (a long poll's share is taken only while it waits alone).")
	fmt.Fprintln(w, "# TYPE satelle_request_cpu_seconds_total counter")
	for i, r := range routes {
		fmt.Fprintf(w, "satelle_request_cpu_seconds_total{route=\"%s\"} %g\n", escape(r), held[i].cpu)
	}
	fmt.Fprintln(w, "# HELP satelle_request_gc_cpu_seconds_total Garbage collector CPU spent while serving requests, by route, split as satelle_request_cpu_seconds_total.")
	fmt.Fprintln(w, "# TYPE satelle_request_gc_cpu_seconds_total counter")
	for i, r := range routes {
		fmt.Fprintf(w, "satelle_request_gc_cpu_seconds_total{route=\"%s\"} %g\n", escape(r), held[i].gc)
	}
	p := Process()
	fmt.Fprintln(w, "# HELP satelle_process_cpu_seconds_total User and system CPU of the process.")
	fmt.Fprintln(w, "# TYPE satelle_process_cpu_seconds_total counter")
	fmt.Fprintf(w, "satelle_process_cpu_seconds_total %g\n", p.CPUSeconds)
	fmt.Fprintln(w, "# HELP satelle_process_gc_cpu_seconds_total CPU of the garbage collector.")
	fmt.Fprintln(w, "# TYPE satelle_process_gc_cpu_seconds_total counter")
	fmt.Fprintf(w, "satelle_process_gc_cpu_seconds_total %g\n", p.GCCPUSeconds)
	fmt.Fprintln(w, "# HELP satelle_background_cpu_seconds_total Process CPU spent while no request was in flight.")
	fmt.Fprintln(w, "# TYPE satelle_background_cpu_seconds_total counter")
	fmt.Fprintf(w, "satelle_background_cpu_seconds_total %g\n", p.BackgroundCPUSeconds)
	fmt.Fprintln(w, "# HELP satelle_commands_total Hub commands, by outcome: committed, refused, shed, no-op or unavailable.")
	fmt.Fprintln(w, "# TYPE satelle_commands_total counter")
	for _, o := range reqtrace.Outcomes {
		fmt.Fprintf(w, "satelle_commands_total{outcome=\"%s\"} %d\n", o, commands[o])
	}
	fmt.Fprintln(w, "# HELP satelle_go_heap_in_use_bytes Bytes in in-use heap spans.")
	fmt.Fprintln(w, "# TYPE satelle_go_heap_in_use_bytes gauge")
	fmt.Fprintf(w, "satelle_go_heap_in_use_bytes %d\n", ReadHeap().InUseBytes)
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

type histogram struct {
	mu     sync.Mutex
	bounds []float64
	counts []uint64
	sum    float64
	n      uint64
}

func newHistogram(bounds []float64) *histogram {
	return &histogram{bounds: bounds, counts: make([]uint64, len(bounds))}
}

func (h *histogram) observe(v float64) {
	h.add(v, 1, v)
}

func (h *histogram) add(v float64, n uint64, sum float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i, _ := slices.BinarySearch(h.bounds, v); i < len(h.bounds) {
		h.counts[i] += n
	}
	h.sum += sum
	h.n += n
}

func (h *histogram) fold(from *metrics.Float64Histogram) {
	for i, c := range from.Counts {
		if c == 0 {
			continue
		}
		lo, hi := from.Buckets[i], from.Buckets[i+1]
		upper, mid := hi, (lo+hi)/2
		switch {
		case math.IsInf(hi, 1):
			upper, mid = math.Inf(1), lo
		case math.IsInf(lo, -1):
			mid = hi
		}
		h.add(upper, c, mid*float64(c))
	}
}

func (h *histogram) write(w io.Writer, name, labels string) {
	h.mu.Lock()
	counts, sum, n := slices.Clone(h.counts), h.sum, h.n
	h.mu.Unlock()
	sep := ""
	if labels != "" {
		sep = ","
	}
	var cumulative uint64
	for i, b := range h.bounds {
		cumulative += counts[i]
		fmt.Fprintf(w, "%s_bucket{%s%sle=\"%g\"} %d\n", name, labels, sep, b, cumulative)
	}
	fmt.Fprintf(w, "%s_bucket{%s%sle=\"+Inf\"} %d\n", name, labels, sep, n)
	braces := ""
	if labels != "" {
		braces = "{" + labels + "}"
	}
	fmt.Fprintf(w, "%s_sum%s %g\n", name, braces, sum)
	fmt.Fprintf(w, "%s_count%s %d\n", name, braces, n)
}
