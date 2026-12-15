package gate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "satelle-gate-test-lock-")
	if err != nil {
		panic(err)
	}
	os.Setenv(LockDirEnv, dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestAcquireIsolatedScope(t *testing.T) {
	// Hold the default user-cache slot (isolated via XDG_CACHE_HOME here).
	cache := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(k, cache)
	}
	t.Setenv(LockDirEnv, "")
	outer, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Close()

	// An inner scope via SATELLE_GATE_LOCK acquires immediately without
	// waiting on the held outer slot.
	innerDir := t.TempDir()
	t.Setenv(LockDirEnv, innerDir)
	gotPath, err := LockPath()
	if err != nil || gotPath != filepath.Join(innerDir, "gate.lock") {
		t.Fatalf("LockPath = %q, %v", gotPath, err)
	}
	inner, err := AcquireWithin(t.Context(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("isolated inner slot blocked on outer slot: %v", err)
	}
	inner.Close()
}

func TestAcquireBoundedQueueWait(t *testing.T) {
	scope := t.TempDir()
	t.Setenv(LockDirEnv, scope)
	slot, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()

	prev := QueueWait
	QueueWait = 60 * time.Millisecond
	t.Cleanup(func() { QueueWait = prev })

	// Unbounded caller context: the suite still returns a clear queue wait
	// once QueueWait passes instead of hanging until a command or test timeout.
	f := &factory.Factory{Dir: t.TempDir()}
	start := time.Now()
	results, err := executeSuite(t.Context(), f, "", &factory.Item{}, []check{{name: "unit"}}, factory.CheckResult{Result: "pass"})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results: %+v", results)
	}
	r := results[0]
	if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS < 40 || elapsed > 2*time.Second {
		t.Fatalf("queue wait: %+v (elapsed %s)", r, elapsed)
	}
	blob, err := f.Blob(r.Output)
	if err != nil || !strings.Contains(string(blob), ErrQueueWait.Error()) {
		t.Fatalf("wait output %q (%v), want %q", blob, err, ErrQueueWait.Error())
	}

	if _, err := AcquireWithin(t.Context(), 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("AcquireWithin error = %v, want %v", err, ErrQueueWait)
	}
}
