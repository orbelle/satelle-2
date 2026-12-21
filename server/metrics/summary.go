package metrics

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

const (
	maxRefusals  = 64
	otherRefusal = "other"
	StepTotal    = "total"
	StepLoad     = "load"
	StepCommit   = "commit"
	StepPostgres = "postgres"
	StepHeld     = "held"
)

var (
	SummarySteps    = []string{StepTotal, StepLoad, StepCommit, StepPostgres, StepHeld}
	SummaryStatuses = []int{200, 409, 503}
	summaryBounds   = append([]float64{0}, LatencyBuckets...)
)

type Quantiles struct {
	MedianSeconds float64 `json:"median_seconds"`
	P95Seconds    float64 `json:"p95_seconds"`
}

type RouteSummary struct {
	Route        string               `json:"route"`
	Requests     uint64               `json:"requests"`
	Statuses     map[string]uint64    `json:"statuses"`
	Steps        map[string]Quantiles `json:"steps"`
	CPUSeconds   float64              `json:"cpu_seconds"`
	GCCPUSeconds float64              `json:"gc_cpu_seconds"`
}

type Summary struct {
	Routes              []RouteSummary    `json:"routes"`
	ProcessCPUSeconds   float64           `json:"process_cpu_seconds"`
	ProcessGCCPUSeconds float64           `json:"process_gc_cpu_seconds"`
	HeapInUseBytes      uint64            `json:"heap_in_use_bytes"`
	Commands            map[string]uint64 `json:"commands"`
	Refusals            map[string]uint64 `json:"refusals"`
}

type distribution struct {
	counts []uint64
	n      uint64
	max    float64
}

func (d *distribution) observe(v float64) {
	if d.counts == nil {
		d.counts = make([]uint64, len(summaryBounds)+1)
	}
	i, _ := slices.BinarySearch(summaryBounds, v)
	d.counts[i]++
	d.n++
	d.max = max(d.max, v)
}

func (d *distribution) merge(o *distribution) {
	if o.n == 0 {
		return
	}
	if d.counts == nil {
		d.counts = make([]uint64, len(summaryBounds)+1)
	}
	for i, c := range o.counts {
		d.counts[i] += c
	}
	d.n += o.n
	d.max = max(d.max, o.max)
}

func (d *distribution) quantile(q float64) float64 {
	if d.n == 0 {
		return 0
	}
	rank := uint64(math.Ceil(q * float64(d.n)))
	var cumulative uint64
	for i, c := range d.counts {
		cumulative += c
		if cumulative >= rank && i < len(summaryBounds) {
			return min(summaryBounds[i], d.max)
		}
	}
	return d.max
}

type routeMinute struct {
	n        uint64
	statuses map[int]uint64
	steps    map[string]*distribution
	cpu, gc  time.Duration
}

func newRouteMinute() *routeMinute {
	r := &routeMinute{statuses: map[int]uint64{}, steps: map[string]*distribution{}}
	for _, s := range SummarySteps {
		r.steps[s] = &distribution{}
	}
	return r
}

type rollingSlot struct {
	minute   int64
	routes   map[string]*routeMinute
	commands map[string]uint64
	refusals map[string]uint64
	cpu, gc  time.Duration
}

type rolling struct {
	mu    sync.Mutex
	slots [windowMinutes]rollingSlot
}

func (w *rolling) slot(at time.Time) *rollingSlot {
	minute := at.Unix() / 60
	slot := &w.slots[minute%windowMinutes]
	if slot.minute != minute || slot.routes == nil {
		*slot = rollingSlot{minute: minute, routes: map[string]*routeMinute{}, commands: map[string]uint64{}, refusals: map[string]uint64{},
			cpu: processCPU(), gc: gcCPU()}
	}
	return slot
}

func countRefusal(refusals map[string]uint64, reason string, n uint64) {
	if _, ok := refusals[reason]; !ok && len(refusals) >= maxRefusals {
		reason = otherRefusal
	}
	refusals[reason] += n
}

func (w *rolling) observe(at time.Time, route string, status int, s Steps) {
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := w.slot(at)
	r, ok := slot.routes[route]
	if !ok {
		r = newRouteMinute()
		slot.routes[route] = r
	}
	r.n++
	r.statuses[status]++
	for name, d := range map[string]time.Duration{StepTotal: s.Total, StepLoad: s.Load, StepCommit: s.Commit, StepPostgres: s.Postgres, StepHeld: s.Held} {
		r.steps[name].observe(d.Seconds())
	}
	r.cpu += s.CPU
	r.gc += s.GC
	if s.Outcome != "" {
		slot.commands[s.Outcome]++
	}
	if s.Refusal != "" {
		countRefusal(slot.refusals, s.Refusal, 1)
	}
}

func (w *rolling) summary(now time.Time, span, uptime time.Duration) Summary {
	minutes := int64(span / time.Minute)
	last := now.Unix() / 60
	out := Summary{Commands: map[string]uint64{}, Refusals: map[string]uint64{}}
	for _, o := range reqtrace.Outcomes {
		out.Commands[o] = 0
	}
	merged := map[string]*routeMinute{}
	cpu, gc := processCPU(), gcCPU()
	startCPU, startGC, oldest := time.Duration(0), time.Duration(0), int64(math.MaxInt64)
	w.mu.Lock()
	w.slot(now)
	for i := range w.slots {
		slot := &w.slots[i]
		if slot.routes == nil || slot.minute > last || slot.minute <= last-minutes {
			continue
		}
		if slot.minute < oldest {
			oldest, startCPU, startGC = slot.minute, slot.cpu, slot.gc
		}
		for o, n := range slot.commands {
			out.Commands[o] += n
		}
		for reason, n := range slot.refusals {
			countRefusal(out.Refusals, reason, n)
		}
		for route, r := range slot.routes {
			m, ok := merged[route]
			if !ok {
				m = newRouteMinute()
				merged[route] = m
			}
			m.n += r.n
			m.cpu += r.cpu
			m.gc += r.gc
			for status, n := range r.statuses {
				m.statuses[status] += n
			}
			for name, d := range r.steps {
				m.steps[name].merge(d)
			}
		}
	}
	w.mu.Unlock()
	if uptime <= span {
		startCPU, startGC = 0, 0
	}
	out.ProcessCPUSeconds, out.ProcessGCCPUSeconds = max(cpu-startCPU, 0).Seconds(), max(gc-startGC, 0).Seconds()
	out.HeapInUseBytes = ReadHeap().InUseBytes
	out.Routes = make([]RouteSummary, 0, len(merged))
	for route, m := range merged {
		rs := RouteSummary{Route: route, Requests: m.n, Statuses: map[string]uint64{}, Steps: map[string]Quantiles{},
			CPUSeconds: m.cpu.Seconds(), GCCPUSeconds: m.gc.Seconds()}
		for _, status := range SummaryStatuses {
			rs.Statuses[strconv.Itoa(status)] = 0
		}
		for status, n := range m.statuses {
			rs.Statuses[strconv.Itoa(status)] += n
		}
		for _, name := range slices.Sorted(maps.Keys(m.steps)) {
			d := m.steps[name]
			rs.Steps[name] = Quantiles{MedianSeconds: d.quantile(0.5), P95Seconds: d.quantile(0.95)}
		}
		out.Routes = append(out.Routes, rs)
	}
	slices.SortFunc(out.Routes, func(a, b RouteSummary) int { return cmp.Compare(a.Route, b.Route) })
	return out
}

func (m *Metrics) Summary(span time.Duration) Summary {
	now := m.now()
	return m.rolling.summary(now, span, now.Sub(m.started))
}
