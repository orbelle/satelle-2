package metrics

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"time"
)

const windowMinutes = 60

type RouteWindow struct {
	Route       string  `json:"route"`
	Requests    uint64  `json:"requests"`
	PerSecond   float64 `json:"per_second"`
	MeanSeconds float64 `json:"mean_seconds"`
	P95Seconds  float64 `json:"p95_seconds"`
	MaxSeconds  float64 `json:"max_seconds"`
}

type minuteStats struct {
	n      uint64
	sum    float64
	max    float64
	counts []uint64
}

type minuteSlot struct {
	minute int64
	routes map[string]*minuteStats
}

type window struct {
	mu    sync.Mutex
	slots [windowMinutes]minuteSlot
}

func (w *window) observe(at time.Time, route string, seconds float64) {
	minute := at.Unix() / 60
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := &w.slots[minute%windowMinutes]
	if slot.minute != minute || slot.routes == nil {
		*slot = minuteSlot{minute: minute, routes: map[string]*minuteStats{}}
	}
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
}

func (w *window) summary(now time.Time, span, measured time.Duration) []RouteWindow {
	minutes := int64(span / time.Minute)
	last := now.Unix() / 60
	merged := map[string]*minuteStats{}
	w.mu.Lock()
	for _, slot := range w.slots {
		if slot.routes == nil || slot.minute > last || slot.minute <= last-minutes {
			continue
		}
		for route, s := range slot.routes {
			m, ok := merged[route]
			if !ok {
				m = &minuteStats{counts: make([]uint64, len(LatencyBuckets)+1)}
				merged[route] = m
			}
			m.n += s.n
			m.sum += s.sum
			m.max = max(m.max, s.max)
			for i, c := range s.counts {
				m.counts[i] += c
			}
		}
	}
	w.mu.Unlock()
	seconds := min(span, max(measured, time.Second)).Seconds()
	out := make([]RouteWindow, 0, len(merged))
	for route, s := range merged {
		out = append(out, RouteWindow{Route: route, Requests: s.n, PerSecond: float64(s.n) / seconds,
			MeanSeconds: s.sum / float64(s.n), P95Seconds: min(s.percentile(0.95), s.max), MaxSeconds: s.max})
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

func (m *Metrics) Recent(span time.Duration) []RouteWindow {
	now := m.now()
	return m.recent.summary(now, span, now.Sub(m.started))
}
