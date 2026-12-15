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

// AC4: command checks on distinct named resources take distinct slots and
// never wait for one another; checks sharing a resource (or both omitting
// it, sharing the default host check slot) still serialise.
func TestNamedResourceSlots(t *testing.T) {
	scope := t.TempDir()
	t.Setenv(LockDirEnv, scope)
	if path, err := ResourceLockPath("go-test"); err != nil || path != filepath.Join(scope, "gate-go-test.lock") {
		t.Fatalf("ResourceLockPath = %q, %v", path, err)
	}
	if path, err := ResourceLockPath(""); err != nil || path != filepath.Join(scope, "gate.lock") {
		t.Fatalf("default ResourceLockPath = %q, %v", path, err)
	}
	for _, bad := range []string{" ", "a/b", `a\b`, ".."} {
		if _, err := ResourceLockPath(bad); err == nil {
			t.Fatalf("ResourceLockPath(%q) accepted", bad)
		}
	}
	goTest, err := AcquireResource(t.Context(), "go-test")
	if err != nil {
		t.Fatal(err)
	}
	defer goTest.Close()
	pr, err := AcquireResourceWithin(t.Context(), "pr", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("pr waited on go-test: %v", err)
	}
	defer pr.Close()
	host, err := AcquireWithin(t.Context(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("default slot waited on a named resource: %v", err)
	}
	defer host.Close()
	for _, resource := range []string{"go-test", "pr", ""} {
		if _, err := AcquireResourceWithin(t.Context(), resource, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
			t.Fatalf("second holder of %q: %v, want %v", resource, err, ErrQueueWait)
		}
	}
}

// AC3: at most n review runs hold a review slot at once, and review slots are
// separate from the host check slot in both directions.
func TestReviewSlotsBoundedAndSeparate(t *testing.T) {
	scope := t.TempDir()
	t.Setenv(LockDirEnv, scope)
	const n = 2
	var held []*os.File
	defer func() {
		for _, f := range held {
			f.Close()
		}
	}()
	for range n {
		slot, err := AcquireReviewWithin(t.Context(), n, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("review slot %d of %d: %v", len(held)+1, n, err)
		}
		held = append(held, slot)
	}
	if _, err := AcquireReviewWithin(t.Context(), n, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("review %d of %d: %v, want %v", n+1, n, err, ErrQueueWait)
	}
	// Reviews at their bound do not obstruct the host check slot.
	host, err := AcquireWithin(t.Context(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("host check slot blocked by review slots: %v", err)
	}
	defer host.Close()
	// Releasing one review slot admits the next review even while a check
	// holds the host check slot.
	held[0].Close()
	held = held[1:]
	slot, err := AcquireReviewWithin(t.Context(), n, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("freed review slot not admitted: %v", err)
	}
	held = append(held, slot)
	paths, err := ReviewLockPaths(0)
	if err != nil || len(paths) != 1 || paths[0] != filepath.Join(scope, "review-0.lock") {
		t.Fatalf("ReviewLockPaths(0) = %v, %v", paths, err)
	}
}
