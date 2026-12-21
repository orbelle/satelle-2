package metrics

import (
	"runtime/metrics"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

type share struct {
	trace   *reqtrace.Trace
	cpu, gc time.Duration
}

type accountant struct {
	mu                       sync.Mutex
	cpu, gc                  time.Duration
	shares                   map[*share]struct{}
	background, backgroundGC time.Duration
}

var process = newAccountant()

func newAccountant() *accountant {
	return &accountant{cpu: processCPU(), gc: gcCPU(), shares: map[*share]struct{}{}}
}

func gcCPU() time.Duration {
	s := []metrics.Sample{{Name: "/cpu/classes/gc/total:cpu-seconds"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return time.Duration(s[0].Value.Float64() * float64(time.Second))
}

func (a *accountant) settle() (background, backgroundGC time.Duration) {
	cpu, gc := processCPU(), gcCPU()
	dc, dg := max(cpu-a.cpu, 0), max(gc-a.gc, 0)
	a.cpu, a.gc = max(cpu, a.cpu), max(gc, a.gc)
	takers := make([]*share, 0, len(a.shares))
	for s := range a.shares {
		if !s.trace.Holding() {
			takers = append(takers, s)
		}
	}
	if len(takers) == 0 {
		for s := range a.shares {
			takers = append(takers, s)
		}
	}
	if len(takers) == 0 {
		a.background += dc
		a.backgroundGC += dg
		return dc, dg
	}
	n := time.Duration(len(takers))
	for _, s := range takers {
		s.cpu += dc / n
		s.gc += dg / n
	}
	return 0, 0
}

func (a *accountant) begin(t *reqtrace.Trace) (s *share, background, backgroundGC time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	background, backgroundGC = a.settle()
	s = &share{trace: t}
	a.shares[s] = struct{}{}
	return s, background, backgroundGC
}

func (a *accountant) end(s *share) (cpu, gc time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settle()
	delete(a.shares, s)
	return s.cpu, s.gc
}

type ProcessCPU struct {
	CPUSeconds             float64 `json:"cpu_seconds"`
	GCCPUSeconds           float64 `json:"gc_cpu_seconds"`
	BackgroundCPUSeconds   float64 `json:"background_cpu_seconds"`
	BackgroundGCCPUSeconds float64 `json:"background_gc_cpu_seconds"`
}

func Process() ProcessCPU {
	process.mu.Lock()
	defer process.mu.Unlock()
	process.settle()
	return ProcessCPU{CPUSeconds: process.cpu.Seconds(), GCCPUSeconds: process.gc.Seconds(),
		BackgroundCPUSeconds: process.background.Seconds(), BackgroundGCCPUSeconds: process.backgroundGC.Seconds()}
}

type Heap struct {
	InUseBytes   uint64 `json:"in_use_bytes"`
	ObjectsBytes uint64 `json:"objects_bytes"`
	GCCycles     uint64 `json:"gc_cycles"`
}

func ReadHeap() Heap {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/heap/unused:bytes"}, {Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(s)
	v := make([]uint64, len(s))
	for i := range s {
		if s[i].Value.Kind() == metrics.KindUint64 {
			v[i] = s[i].Value.Uint64()
		}
	}
	return Heap{InUseBytes: v[0] + v[1], ObjectsBytes: v[0], GCCycles: v[2]}
}
