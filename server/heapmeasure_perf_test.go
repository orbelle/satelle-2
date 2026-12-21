//go:build perf

package server_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/perf"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

// HeapLedgerEnv names a local runtime directory whose ledger
// TestFactoryHeapOfALocalLedger copies into Postgres and loads the way
// satelle-server loads a factory on its first request, reporting the heap
// its chain takes (sto_5a4b199a). Unset, the measurement does not run.
const HeapLedgerEnv = "SATELLE_HEAP_LEDGER"

func TestFactoryHeapOfALocalLedger(t *testing.T) {
	src := os.Getenv(HeapLedgerEnv)
	if src == "" {
		t.Skip(HeapLedgerEnv + " names no local ledger to measure")
	}
	dir := t.TempDir()
	for _, name := range []string{"ledger.db", "ledger.db-wal", "ledger.db-shm"} {
		copyFile(t, filepath.Join(src, name), filepath.Join(dir, name))
	}
	state, err := (&factory.Factory{Dir: dir}).Snapshot()
	if err != nil {
		t.Fatalf("read the copy: %v", err)
	}
	t.Logf("the copy holds factory %s at sequence %d: %d events", state.HubID, state.Sequence, len(state.Events))

	m := newManyFactories(t)
	db, err := ledgerpg.Open(t.Context(), m.u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sealed := *state
	sealed.Events = nil
	if err := db.Store("").Commit(factory.Head{}, state.Events, &sealed); err != nil {
		t.Fatalf("copy the chain into Postgres: %v", err)
	}
	id := state.HubID
	state = nil
	m.e.restart(withDatabase(m.u, namedPress))
	began := time.Now()
	status, _ := m.e.bearer(server.HubPrefix+id+"/v1/whoami", m.token)
	heap, ok := m.e.srv.Metrics.FactoryHeap(id)
	if !ok {
		t.Fatalf("the copy was not loaded on its first request (%d)", status)
	}
	t.Logf("factory %s loaded on its first request: heap %.1f MB (satelle_factory_heap_bytes %d)", id, float64(heap)/(1<<20), heap)
	perf.ReportDuration(t, "first-load", time.Since(began), 2, time.Second)
	perf.ReportBytes(t, "factory-heap", uint64(heap), 1.5, 16<<20)
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}
