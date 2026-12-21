//go:build perf

package hub

import (
	"runtime"
	"testing"

	"github.com/orbelle/satelle/v2/internal/perf"
)

const snapshotHeapBound = 4 << 20

func liveHeap(collections int) uint64 {
	for range collections {
		runtime.GC()
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

func TestAC1ASnapshotOf20000ItemsAddsAHeapUnderAFixedBound(t *testing.T) {
	g := growHub(t, 20_000)
	g.h.ServeHTTP(&countingWriter{}, snapshotRequest(g.token))
	base := liveHeap(2)
	var most uint64
	next := 0
	w := &countingWriter{each: func(total int) {
		if total < next {
			return
		}
		next = total + 1<<20
		if live := liveHeap(1); live > base {
			most = max(most, live-base)
		}
	}}
	g.h.ServeHTTP(w, snapshotRequest(g.token))
	if w.status != 200 {
		t.Fatalf("AC1: GET %s answered %d", SnapshotPath, w.status)
	}
	if w.total < 4*snapshotHeapBound {
		t.Fatalf("AC1: the snapshot is %d bytes, too small to show a bound of %d", w.total, snapshotHeapBound)
	}
	perf.ReportBytes(t, "live-heap-added-by-a-snapshot-of-20000-items", most, 2, 4<<20)
	if most > snapshotHeapBound {
		t.Fatalf("AC1: a %d byte snapshot added %d bytes of live heap, over the %d bound", w.total, most, snapshotHeapBound)
	}
}
