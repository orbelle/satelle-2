package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	// The outcome is asserted (a queue wait of at least QueueWait), not the
	// wall clock: a loaded race run can stretch the return by seconds. Only a
	// return that never comes, the hang this guards against, fails on time.
	f := &factory.Factory{Dir: t.TempDir()}
	type outcome struct {
		results []factory.CheckResult
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		results, err := executeSuite(t.Context(), f, "", &factory.Item{}, []check{{name: "unit"}}, factory.CheckResult{Result: "pass"})
		done <- outcome{results, err}
	}()
	var got outcome
	select {
	case got = <-done:
	case <-time.After(time.Minute):
		t.Fatal("suite did not return a queue wait: it hung on the held slot")
	}
	results, err := got.results, got.err
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results: %+v", results)
	}
	r := results[0]
	if r.Result != "wait" || r.Cause != "queue" || r.QueuedMS < 40 {
		t.Fatalf("queue wait: %+v", r)
	}
	blob, err := f.Blob(r.Output)
	if err != nil || !strings.Contains(string(blob), ErrQueueWait.Error()) {
		t.Fatalf("wait output %q (%v), want %q", blob, err, ErrQueueWait.Error())
	}

	if _, err := AcquireWithin(t.Context(), 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("AcquireWithin error = %v, want %v", err, ErrQueueWait)
	}
}

// tickets counts the waiters queued for the active slot.
func tickets(t *testing.T) int {
	t.Helper()
	path, err := LockPath()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(path + ".queue")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if _, ok := parseTicket(e.Name()); ok {
			n++
		}
	}
	return n
}

// live counts the waiters queued and waiting for the active slot: tickets a
// waiter holds locked. A kept place whose waiter is away is not counted. It
// looks under the queue lock, as enqueue and take do, so its probe never
// makes a waiter's own ticket look held by another.
func live(t *testing.T) int {
	t.Helper()
	path, err := LockPath()
	if err != nil {
		t.Fatal(err)
	}
	q := queue{dir: path + ".queue", mutex: path + ".queue.lock"}
	n := 0
	err = q.locked(context.Background(), func() error {
		names, err := q.list()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			f, free, err := q.claim(name.String())
			if err != nil {
				return err
			}
			if free {
				f.Close()
				continue
			}
			if _, err := os.Stat(filepath.Join(q.dir, name.String())); err == nil {
				n++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// until waits for cond, failing after a few seconds.
func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waiter is one caller of AcquireTicket in serve.
type waiter struct {
	name string
	ctx  context.Context
	t    Ticket
}

// serve queues each waiter in turn behind the held slot (each holding its
// place before the next arrives), releases the slot, and returns the order
// the waiters then took it in.
func serve(t *testing.T, held *os.File, waiters []waiter) []string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	for i, w := range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slot, err := AcquireTicket(w.ctx, w.t, 0)
			if err != nil {
				return
			}
			mu.Lock()
			got = append(got, w.name)
			mu.Unlock()
			time.Sleep(30 * time.Millisecond) // hold it past a few polls
			slot.Close()
		}()
		// Live tickets, not files: a kept place already on disk must not
		// count as a waiter that has not yet reclaimed it.
		until(t, w.name+" queued", func() bool { return live(t) >= i+1 })
	}
	held.Close()
	wg.Wait()
	return got
}

// AC1: waiters A, B and C that queue in that order behind a held slot take
// it in that order as each holder releases it.
func TestAcquireServesWaitersInArrivalOrder(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	got := serve(t, held, []waiter{{"A", ctx, Ticket{}}, {"B", ctx, Ticket{}}, {"C", ctx, Ticket{}}})
	if strings.Join(got, ",") != "A,B,C" {
		t.Fatalf("AC1: served %v, want A,B,C", got)
	}
	if n := tickets(t); n != 0 {
		t.Fatalf("AC1: %d tickets left behind", n)
	}
}

// AC2: a release train's gate arriving behind queued story waiters takes
// the slot first; the stories follow in arrival order.
func TestAcquireServesTheTrainAheadOfQueuedStories(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	story := t.Context()
	train := WithPriority(t.Context(), PriorityTrain)
	if PriorityOf(train) != PriorityTrain || PriorityOf(story) != PriorityStory {
		t.Fatal("AC2: priority not carried by the context")
	}
	got := serve(t, held, []waiter{
		{"A", story, Ticket{Priority: PriorityOf(story)}},
		{"B", story, Ticket{Priority: PriorityOf(story)}},
		{"train", train, Ticket{Priority: PriorityOf(train)}},
	})
	if strings.Join(got, ",") != "train,A,B" {
		t.Fatalf("AC2: served %v, want train,A,B", got)
	}
}

// AC3: a queued waiter whose context is cancelled, and the ticket of a
// waiter whose process exited (its file left behind, no longer locked),
// are skipped and removed: the next live waiter takes the slot at once.
func TestAcquireSkipsCancelledAndExitedWaiters(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(LockDirEnv, dir)
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The ticket of an exited process, first in line: no process holds it.
	exited := filepath.Join(dir, "gate.lock.queue", ticketName{class: PriorityTrain, seq: 1, key: "-"}.String())
	if err := os.WriteFile(exited, nil, 0600); err != nil {
		t.Fatal(err)
	}
	gone := func() bool { _, err := os.Stat(exited); return errors.Is(err, os.ErrNotExist) }
	cancelled, cancel := context.WithCancel(t.Context())
	cancelledErr := make(chan error, 1)
	go func() {
		slot, err := AcquireTicket(cancelled, Ticket{}, 0)
		if slot != nil {
			slot.Close()
		}
		cancelledErr <- err
	}()
	until(t, "the exited ticket removed and the cancelled waiter queued", func() bool { return gone() && tickets(t) == 1 })
	took := make(chan time.Time, 1)
	go func() {
		slot, err := AcquireTicket(t.Context(), Ticket{}, 0)
		if err != nil {
			t.Error(err)
			took <- time.Time{}
			return
		}
		took <- time.Now()
		slot.Close()
	}()
	until(t, "the live waiter queued", func() bool { return tickets(t) == 2 })
	cancel()
	if err := <-cancelledErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("AC3: cancelled waiter returned %v", err)
	}
	if n := tickets(t); n != 1 {
		t.Fatalf("AC3: the cancelled waiter's ticket was not removed: %d tickets", n)
	}
	released := time.Now()
	held.Close()
	at := <-took
	if at.IsZero() || at.Sub(released) > 2*time.Second {
		t.Fatalf("AC3: the live waiter stalled %s behind stale tickets", at.Sub(released))
	}
	if n := tickets(t); n != 0 {
		t.Fatalf("AC3: %d tickets left behind", n)
	}
}

// A keyed waiter that gives up at its bound keeps its place for its retry:
// it is skipped while away, and on return goes ahead of later arrivals.
func TestAcquireKeepsAKeyedPlaceAcrossARetry(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireTicket(t.Context(), Ticket{Key: "sto_a@rev"}, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("keyed waiter: %v, want %v", err, ErrQueueWait)
	}
	if n := tickets(t); n != 1 {
		t.Fatalf("the keyed place was not kept: %d tickets", n)
	}
	ctx := t.Context()
	got := serve(t, held, []waiter{{"later", ctx, Ticket{}}, {"returning", ctx, Ticket{Key: "sto_a@rev"}}})
	if strings.Join(got, ",") != "returning,later" {
		t.Fatalf("served %v, want returning,later", got)
	}
	// An unkeyed waiter that gives up keeps no place.
	held, err = Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := AcquireWithin(t.Context(), 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatal(err)
	}
	if n := tickets(t); n != 0 {
		t.Fatalf("an unkeyed waiter kept a place: %d tickets", n)
	}
}

// AC3: a waiter whose context is already cancelled neither queues nor takes
// a free slot; one cancelled while queued returns ctx.Err(), never the slot,
// and leaves no ticket behind.
func TestAcquireReturnsNoSlotToACancelledWaiter(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if slot, err := AcquireTicket(done, Ticket{Key: "sto_a@rev"}, 0); slot != nil || !errors.Is(err, context.Canceled) {
		if slot != nil {
			slot.Close()
		}
		t.Fatalf("AC3: a cancelled waiter took the free slot: %v", err)
	}
	if n := tickets(t); n != 0 {
		t.Fatalf("AC3: a cancelled waiter queued: %d tickets", n)
	}
	// The slot is still free for a live waiter.
	slot, err := AcquireWithin(t.Context(), time.Second)
	if err != nil {
		t.Fatalf("AC3: the slot was left held: %v", err)
	}
	// Waiters cancelled while queued, released around the moment of
	// cancellation: none returns a slot along with its error.
	for i := range 20 {
		ctx, cancel := context.WithCancel(t.Context())
		got := make(chan error, 1)
		go func() {
			s, err := AcquireTicket(ctx, Ticket{}, 0)
			if s != nil {
				s.Close()
				if err == nil && ctx.Err() != nil {
					err = errors.New("took the slot after its context was cancelled")
				}
			}
			got <- err
		}()
		until(t, "the waiter queued", func() bool { return live(t) == 1 })
		cancel()
		if i%2 == 0 {
			slot.Close() // free the slot as the cancellation lands
		}
		if err := <-got; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("AC3: run %d: %v", i, err)
		}
		if n := tickets(t); n != 0 {
			t.Fatalf("AC3: run %d: %d tickets left behind", i, n)
		}
		if i%2 == 0 {
			if slot, err = AcquireWithin(t.Context(), time.Second); err != nil {
				t.Fatalf("AC3: run %d: the slot was not handed on: %v", i, err)
			}
		}
	}
	slot.Close()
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

// AC2 (sto_b1a7c304): a context scoped with WithSlotDir takes its check and
// review slots in its own directory, so two embedded drivers in one process
// (parallel tests) never wait on each other's slots, while the process
// scope (SATELLE_GATE_LOCK) is left as it is.
func TestWithSlotDirIsolatesSlotsWithinAProcess(t *testing.T) {
	process := t.TempDir()
	t.Setenv(LockDirEnv, process)
	a, b := t.TempDir(), t.TempDir()
	ctxA, ctxB := WithSlotDir(t.Context(), a), WithSlotDir(t.Context(), b)
	if WithSlotDir(t.Context(), " ") != t.Context() {
		t.Fatal("an empty slot dir changed the context")
	}

	// Every review slot of scope a is held: scope b and the process scope
	// still admit a review at once, and a third review in a queues.
	var held []*os.File
	defer func() {
		for _, f := range held {
			f.Close()
		}
	}()
	for range 2 {
		slot, err := AcquireReviewWithin(ctxA, 2, 50*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, slot)
	}
	if _, err := AcquireReviewWithin(ctxA, 2, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("third review in scope a: %v, want %v", err, ErrQueueWait)
	}
	for name, ctx := range map[string]context.Context{"scope b": ctxB, "process scope": t.Context()} {
		slot, err := AcquireReviewWithin(ctx, 1, 50*time.Millisecond)
		if err != nil {
			t.Fatalf("%s waited on scope a's review slots: %v", name, err)
		}
		held = append(held, slot)
	}

	// The host check slot likewise: held in a, free in b.
	host, err := AcquireWithin(ctxA, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	held = append(held, host)
	if _, err := AcquireWithin(ctxA, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("second check in scope a: %v, want %v", err, ErrQueueWait)
	}
	other, err := AcquireResourceWithin(ctxB, "", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("scope b waited on scope a's check slot: %v", err)
	}
	held = append(held, other)

	for dir, want := range map[string][]string{
		a:       {"gate.lock", "review-0.lock", "review-1.lock"},
		b:       {"gate.lock", "review-0.lock"},
		process: {"review-0.lock"},
	} {
		for _, name := range want {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Errorf("%s not in its scope %s: %v", name, dir, err)
			}
		}
	}
	if path, err := LockPath(); err != nil || path != filepath.Join(process, "gate.lock") {
		t.Fatalf("LockPath = %q, %v: the process scope moved", path, err)
	}
}

func TestAC4QueuedSuitesKeepArrivalOrderBehindTheTrain(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireTicket(t.Context(), Ticket{Key: "sto_a@rev"}, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("AC4: the first suite's wait: %v, want %v", err, ErrQueueWait)
	}
	queued := make(chan string, 1)
	var mu sync.Mutex
	var order []string
	running := 0
	overlap := false
	var wg sync.WaitGroup
	for _, w := range []struct {
		name string
		t    Ticket
	}{
		{"later", Ticket{Key: "sto_b@rev"}},
		{"returning", Ticket{Key: "sto_a@rev"}},
		{"train", Ticket{Priority: PriorityTrain, Key: "cnd_c@rev"}},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := WithQueued(t.Context(), func() { queued <- w.name })
			slot, err := AcquireTicket(ctx, w.t, 0)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			order = append(order, w.name)
			running++
			overlap = overlap || running > 1
			mu.Unlock()
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			slot.Close()
		}()
		if got := <-queued; got != w.name {
			t.Fatalf("AC4: %s reported its place, want %s", got, w.name)
		}
	}
	held.Close()
	wg.Wait()
	if strings.Join(order, ",") != "train,returning,later" {
		t.Fatalf("AC4: served %v, want train,returning,later", order)
	}
	if overlap {
		t.Fatal("AC4: two suites held one slot at once")
	}
}
