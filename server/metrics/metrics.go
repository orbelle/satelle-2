package metrics

import (
	"cmp"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DefaultSlow = time.Second
	DefaultWarn = 5 * time.Second
	maxRoutes   = 64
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
	mu         sync.Mutex
	routes     map[string]*histogram
	load       *histogram
	commit     *histogram
	stateBytes atomic.Int64
	polls      atomic.Int64
	heaps      sync.Map // factory hub ID -> int64 bytes
	opaque     atomic.Int64
	origins    sync.Map              // originKey -> *atomic.Int64
	mismatches map[mismatchKey]int64 // by factory and kind, under mu
	ledgers    sync.Map              // key -> func() LedgerCounts
}

// LedgerCounts is how one factory's ledger caches in this process came up
// to date: by reading only the rows changed since their head (catch-ups,
// sto_c1a132a7) or by loading the whole state again (loads).
type LedgerCounts struct {
	Factory                     string
	ViewCatchUps, CacheCatchUps uint64
	ViewLoads                   uint64
}

// WatchLedger reports counts, read at each scrape, under key until
// ForgetLedger(key); the factory a key reports may change (a store rebinds).
func (m *Metrics) WatchLedger(key string, counts func() LedgerCounts) { m.ledgers.Store(key, counts) }

// ForgetLedger stops reporting key.
func (m *Metrics) ForgetLedger(key string) { m.ledgers.Delete(key) }

type originKey struct{ factory, field, outcome string }

// CountOrigin counts a command field its token does not vouch for (Fable's
// split design, section 7): field is host, session, driver host or retire
// host; outcome is recorded (as sent), refused, or cleared (the token names
// no host and the entry records none).
func (m *Metrics) CountOrigin(factory, field, outcome string) {
	n, _ := m.origins.LoadOrStore(originKey{factory, field, outcome}, new(atomic.Int64))
	n.(*atomic.Int64).Add(1)
}

// Origins is the count of one (factory, field, outcome).
func (m *Metrics) Origins(factory, field, outcome string) int64 {
	if n, ok := m.origins.Load(originKey{factory, field, outcome}); ok {
		return n.(*atomic.Int64).Load()
	}
	return 0
}

// CountOpaqueToken counts an opaque access token of the previous release
// accepted on a hub request by lookup, while the opaque-token setting
// allows it (sto_3491dfaf AC9).
func (m *Metrics) CountOpaqueToken() { m.opaque.Add(1) }

// OpaqueTokens is the count of opaque access tokens accepted.
func (m *Metrics) OpaqueTokens() int64 { return m.opaque.Load() }

// SetFactoryHeap records the heap a factory's chain took when this process
// loaded it (its CachedLedger, LedgerView and story index), measured as the
// live heap after a collection before and after the load (sto_5a4b199a).
func (m *Metrics) SetFactoryHeap(factory string, bytes int64) { m.heaps.Store(factory, max(bytes, 0)) }

// FactoryHeap is the heap SetFactoryHeap recorded for factory.
func (m *Metrics) FactoryHeap(factory string) (int64, bool) {
	v, ok := m.heaps.Load(factory)
	if !ok {
		return 0, false
	}
	return v.(int64), true
}

func New(logger *log.Logger, debug bool, slow, warn time.Duration) *Metrics {
	if slow <= 0 {
		slow = DefaultSlow
	}
	if warn <= 0 {
		warn = DefaultWarn
	}
	return &Metrics{Log: logger, Debug: debug, Slow: slow, Warn: warn, started: time.Now(),
		routes: map[string]*histogram{}, load: newHistogram(LatencyBuckets), commit: newHistogram(LatencyBuckets)}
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
	return mux
}

func (m *Metrics) Write(w io.Writer) {
	fmt.Fprintln(w, "# HELP satelle_request_duration_seconds Time to serve a /v1 request, by route.")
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
	fmt.Fprintln(w, "# HELP satelle_opaque_tokens_total Opaque access tokens of the previous release accepted on a hub request by lookup.")
	fmt.Fprintln(w, "# TYPE satelle_opaque_tokens_total counter")
	fmt.Fprintf(w, "satelle_opaque_tokens_total %d\n", m.opaque.Load())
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
	var heaps []string
	m.heaps.Range(func(k, _ any) bool { heaps = append(heaps, k.(string)); return true })
	slices.Sort(heaps)
	fmt.Fprintln(w, "# HELP satelle_factory_heap_bytes Live heap a factory's chain took when this process loaded it, by factory.")
	fmt.Fprintln(w, "# TYPE satelle_factory_heap_bytes gauge")
	for _, f := range heaps {
		n, _ := m.FactoryHeap(f)
		fmt.Fprintf(w, "satelle_factory_heap_bytes{factory=\"%s\"} %d\n", escape(f), n)
	}
	var ledgers []LedgerCounts
	m.ledgers.Range(func(_, v any) bool { ledgers = append(ledgers, v.(func() LedgerCounts)()); return true })
	slices.SortFunc(ledgers, func(a, b LedgerCounts) int { return strings.Compare(a.Factory, b.Factory) })
	fmt.Fprintln(w, "# HELP satelle_ledger_catchups_total Times a factory's ledger cache came up to date by reading only the rows changed since its head (another machine's commits), by factory and cache (view: reads; command: commands).")
	fmt.Fprintln(w, "# TYPE satelle_ledger_catchups_total counter")
	for _, l := range ledgers {
		fmt.Fprintf(w, "satelle_ledger_catchups_total{factory=\"%s\",cache=\"view\"} %d\n", escape(l.Factory), l.ViewCatchUps)
		fmt.Fprintf(w, "satelle_ledger_catchups_total{factory=\"%s\",cache=\"command\"} %d\n", escape(l.Factory), l.CacheCatchUps)
	}
	fmt.Fprintln(w, "# HELP satelle_ledger_view_loads_total Times a factory's read cache loaded its whole state again rather than catching up, by factory.")
	fmt.Fprintln(w, "# TYPE satelle_ledger_view_loads_total counter")
	for _, l := range ledgers {
		fmt.Fprintf(w, "satelle_ledger_view_loads_total{factory=\"%s\"} %d\n", escape(l.Factory), l.ViewLoads)
	}
	var origins []originKey
	m.origins.Range(func(k, _ any) bool { origins = append(origins, k.(originKey)); return true })
	slices.SortFunc(origins, func(a, b originKey) int {
		return strings.Compare(a.factory+"\x00"+a.field+"\x00"+a.outcome, b.factory+"\x00"+b.field+"\x00"+b.outcome)
	})
	fmt.Fprintln(w, "# HELP satelle_origin_mismatch_total Command fields naming a host or session the token does not vouch for, by factory, field and outcome.")
	fmt.Fprintln(w, "# TYPE satelle_origin_mismatch_total counter")
	for _, k := range origins {
		fmt.Fprintf(w, "satelle_origin_mismatch_total{factory=\"%s\",field=\"%s\",outcome=\"%s\"} %d\n", escape(k.factory), escape(k.field), escape(k.outcome), m.Origins(k.factory, k.field, k.outcome))
	}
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
