//go:build perf

package pages_test

import (
	"runtime"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/internal/perf"
)

func heap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestTheMemoryOfWhatIsKeptStaysUnderItsLimitAC6(t *testing.T) {
	const most = 32 << 20
	w := newWorld(t)
	w.long(4000)
	paths := w.factories(10)
	w.handler = pages.New(w.source, site, most)
	before := heap()
	for _, path := range paths {
		w.page(path)
	}
	held := max(heap(), before) - before
	perf.ReportBytes(t, "heap-of-the-factories-kept", held, 2, 4<<20)
	if held > most || held < most/3 {
		t.Errorf("AC6: with a limit of %d bytes, %d are held", most, held)
	}
}
