package metrics

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

const windowMinutes = 60

type RouteWindow struct {
	Route       string  `json:"route"`
	Requests    uint64  `json:"requests"`
	PerSecond   float64 `json:"per_second"`
	MeanSeconds float64 `json:"mean_seconds"`
	P95Seconds  float64 `json:"p95_seconds"`
	MaxSeconds  float64 `json:"max_seconds"`
	CPUSeconds  float64 `json:"cpu_seconds"`
	GCSeconds   float64 `json:"gc_cpu_seconds"`
}

type Usage struct {
	CPUSeconds             float64           `json:"cpu_seconds"`
	GCCPUSeconds           float64           `json:"gc_cpu_seconds"`
	RequestCPUSeconds      float64           `json:"request_cpu_seconds"`
	BackgroundCPUSeconds   float64           `json:"background_cpu_seconds"`
	BackgroundGCCPUSeconds float64           `json:"background_gc_cpu_seconds"`
	Commands               map[string]uint64 `json:"commands"`
}

type minuteStats struct {
	n       uint64
	sum     float64
	max     float64
	cpu, gc float64
	counts  []uint64
}

type minuteSlot struct {
	minute                   int64
	routes                   map[string]*minuteStats
	background, backgroundGC float64
	commands                 map[string]uint64
}

type window struct {
	mu    sync.Mutex
	slots [windowMinutes]minuteSlot
}

func (w *window) slot(at time.Time) *minuteSlot {
	minute := at.Unix() / 60
	slot := &w.slots[minute%windowMinutes]
	if slot.minute != minute || slot.routes == nil {
		*slot = minuteSlot{minute: minute, routes: map[string]*minuteStats{}, commands: map[string]uint64{}}
	}
	return slot
}

func (w *window) background(at time.Time, cpu, gc time.Duration) {
	if cpu <= 0 && gc <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := w.slot(at)
	slot.background += cpu.Seconds()
	slot.backgroundGC += gc.Seconds()
}

func (w *window) command(at time.Time, outcome string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.slot(at).commands[outcome]++
}

func (w *window) observe(at time.Time, route string, seconds float64, cpu, gc time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := w.slot(at)
	s, ok := slot.routes[route]
	if !ok {
		s = &minuteStats{counts: make([]uint64, len(LatencyBuckets)+1)}
		slot.routes[route] = s
	}
	i, _ := slices.BinarySearch(LatencyBuckets, seconds)
	s.counts[i]++
	s.n++
	s.sum += seconds
	s.max = max(s.max, seconds)
	s.cpu += cpu.Seconds()
	s.gc += gc.Seconds()
}

func (w *window) inSpan(now time.Time, span time.Duration, visit func(*minuteSlot)) {
	minutes := int64(span / time.Minute)
	last := now.Unix() / 60
	for i := range w.slots {
		slot := &w.slots[i]
		if slot.routes == nil || slot.minute > last || slot.minute <= last-minutes {
			continue
		}
		visit(slot)
	}
}

func (w *window) usage(now time.Time, span time.Duration) Usage {
	u := Usage{Commands: map[string]uint64{}}
	for _, o := range reqtrace.Outcomes {
		u.Commands[o] = 0
	}
	w.mu.Lock()
	w.inSpan(now, span, func(slot *minuteSlot) {
		u.BackgroundCPUSeconds += slot.background
		u.BackgroundGCCPUSeconds += slot.backgroundGC
		for _, s := range slot.routes {
			u.RequestCPUSeconds += s.cpu
			u.GCCPUSeconds += s.gc
		}
		for o, n := range slot.commands {
			u.Commands[o] += n
		}
	})
	w.mu.Unlock()
	u.CPUSeconds = u.RequestCPUSeconds + u.BackgroundCPUSeconds
	u.GCCPUSeconds += u.BackgroundGCCPUSeconds
	return u
}

func (w *window) summary(now time.Time, span, measured time.Duration) []RouteWindow {
	merged := map[string]*minuteStats{}
	w.mu.Lock()
	w.inSpan(now, span, func(slot *minuteSlot) {
		for route, s := range slot.routes {
			m, ok := merged[route]
			if !ok {
				m = &minuteStats{counts: make([]uint64, len(LatencyBuckets)+1)}
				merged[route] = m
			}
			m.n += s.n
			m.sum += s.sum
			m.max = max(m.max, s.max)
			m.cpu += s.cpu
			m.gc += s.gc
			for i, c := range s.counts {
				m.counts[i] += c
			}
		}
	})
	w.mu.Unlock()
	seconds := min(span, max(measured, time.Second)).Seconds()
	out := make([]RouteWindow, 0, len(merged))
	for route, s := range merged {
		out = append(out, RouteWindow{Route: route, Requests: s.n, PerSecond: float64(s.n) / seconds,
			MeanSeconds: s.sum / float64(s.n), P95Seconds: min(s.percentile(0.95), s.max), MaxSeconds: s.max,
			CPUSeconds: s.cpu, GCSeconds: s.gc})
	}
	slices.SortFunc(out, func(a, b RouteWindow) int { return cmp.Compare(a.Route, b.Route) })
	return out
}

func (s *minuteStats) percentile(q float64) float64 {
	rank := uint64(math.Ceil(q * float64(s.n)))
	var cumulative uint64
	for i, c := range s.counts {
		cumulative += c
		if cumulative >= rank && i < len(LatencyBuckets) {
			return LatencyBuckets[i]
		}
	}
	return s.max
}

func (m *Metrics) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Metrics) Usage(span time.Duration) Usage {
	return m.recent.usage(m.now(), span)
}

func (m *Metrics) Recent(span time.Duration) []RouteWindow {
	now := m.now()
	return m.recent.summary(now, span, now.Sub(m.started))
}
