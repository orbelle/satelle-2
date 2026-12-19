package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const helperEnv = "SATELLE_GATE_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		os.Exit(m.Run())
	}
	if err := testutil.DisableGitFsync(); err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "satelle-gate-test-lock-")
	if err != nil {
		panic(err)
	}
	os.Setenv(LockDirEnv, dir)
	code := testutil.Main(m)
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
	if at.IsZero() || testutil.Overran(at.Sub(released), 2*time.Second) {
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

// trainTickets lists the train-class tickets of the default slot's queue.
func trainTickets(t *testing.T) []Queued {
	t.Helper()
	q, err := Queue(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	var out []Queued
	for _, e := range q {
		if e.Priority == PriorityTrain {
			out = append(out, e)
		}
	}
	return out
}

// AC1 (sto_6edba8de): a train waiter that gave up at its bound keeps a
// place that story waiters cannot pass: the slot released while it is away
// stays free for it, and on return it takes the slot before every story
// queued meanwhile, which follow in arrival order.
func TestAKeptTrainPlaceHoldsTheSlotAgainstStories(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	probe := Ticket{Priority: PriorityTrain, Key: "cnd_a@failed-without-sto_b"}
	if _, err := AcquireTicket(t.Context(), probe, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("the probe behind a held slot: %v, want %v", err, ErrQueueWait)
	}
	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	take := func(name string, tk Ticket) {
		defer wg.Done()
		slot, err := AcquireTicket(t.Context(), tk, 0)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		got = append(got, name)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		slot.Close()
	}
	for i, name := range []string{"story-1", "story-2", "story-3"} {
		wg.Add(1)
		go take(name, Ticket{Key: "sto_" + name + "@rev"})
		until(t, name+" queued", func() bool { return live(t) >= i+1 })
	}
	held.Close() // the slow check ends while the probe is away
	// Not a poll: a window in which no story check may take the slot.
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	early := slices.Clone(got)
	mu.Unlock()
	if len(early) != 0 {
		t.Fatalf("AC1: stories %v took the slot the probe keeps its place for", early)
	}
	wg.Add(1)
	go take("probe", probe)
	wg.Wait()
	if strings.Join(got, ",") != "probe,story-1,story-2,story-3" {
		t.Fatalf("AC1: served %v, want the probe before every story", got)
	}
	// A kept place of the same class is still skipped: a train waiter
	// never idles the slot for another train waiter that is away.
	held, err = Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "cnd_a@x"}, 50*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatal(err)
	}
	held.Close()
	other, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "cnd_b@y"}, time.Second)
	if err != nil {
		t.Fatalf("a train waiter waited behind another train's kept place: %v", err)
	}
	other.Close()
}

// AC2 (sto_6edba8de): a suite run under WithQueueKey keeps one place by
// that key while its revision changes between attempts (a probe rebuilt on
// every sweep): the same ticket, at the same place, ahead of a later train
// waiter.
func TestAQueueKeyKeepsOnePlaceAcrossRevisions(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	prev := QueueWait
	QueueWait = 50 * time.Millisecond
	t.Cleanup(func() { QueueWait = prev })
	held, err := Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	f := &factory.Factory{Dir: t.TempDir()}
	it := &factory.Item{ID: "cnd_a"}
	ctx := WithQueueKey(WithPriority(t.Context(), PriorityTrain), "cnd_a@failed-without-sto_b")
	if QueueKeyOf(ctx) != "cnd_a@failed-without-sto_b" || QueueKeyOf(t.Context()) != "" {
		t.Fatal("AC2: the queue key is not carried by the context")
	}
	suite := func(revision string) {
		t.Helper()
		results, err := executeSuite(ctx, f, "", it, []check{{name: "it"}}, factory.CheckResult{Result: "pass", Revision: revision})
		if err != nil || len(results) != 1 || results[0].Cause != "queue" {
			t.Fatalf("AC2: suite behind a held slot: %+v %v", results, err)
		}
	}
	suite("1111111111111111111111111111111111111111")
	first := trainTickets(t)
	if len(first) != 1 || first[0].Live || first[0].Key != KeyDigest("cnd_a@failed-without-sto_b") || first[0].Kept.IsZero() {
		t.Fatalf("AC2: the probe's kept ticket: %+v", first)
	}
	// A later train waiter arrives while the probe is away.
	if _, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "cnd_z@rev"}, 20*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatal(err)
	}
	suite("2222222222222222222222222222222222222222") // rebuilt: another revision, the same key
	again := trainTickets(t)
	if len(again) != 2 || again[0].Name != first[0].Name || again[0].Seq != first[0].Seq {
		t.Fatalf("AC2: the probe's ticket moved: before %+v, after %+v", first, again)
	}
}

// AC3/AC1 (sto_6edba8de): Reserve keeps places for waiters that have not
// asked yet, in order, ahead of story waiters; each claims its own place
// when it asks; Forget gives up a place no waiter will take.
func TestReserveKeepsPlacesAndForgetGivesThemUp(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain}); err == nil {
		t.Fatal("an unkeyed reservation was accepted")
	}
	for _, key := range []string{"p1", "p2"} {
		if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain, Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	// Reserving again renews a place, never adds one.
	if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain, Key: "p1"}); err != nil {
		t.Fatal(err)
	}
	q := trainTickets(t)
	if len(q) != 2 || q[0].Key != KeyDigest("p1") || q[1].Key != KeyDigest("p2") {
		t.Fatalf("reserved places: %+v", q)
	}
	// A story waiter waits behind the reserved places, though the slot is free.
	if _, err := AcquireTicket(t.Context(), Ticket{Key: "sto_a@rev"}, 100*time.Millisecond); !errors.Is(err, ErrQueueWait) {
		t.Fatalf("a story took the slot reserved for the probes: %v", err)
	}
	p1, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "p1"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	p1.Close()
	if err := Forget(t.Context(), "", "p2"); err != nil {
		t.Fatal(err)
	}
	if q := trainTickets(t); len(q) != 0 {
		t.Fatalf("places left after the probes: %+v", q)
	}
	story, err := AcquireTicket(t.Context(), Ticket{Key: "sto_a@rev"}, time.Second)
	if err != nil {
		t.Fatalf("the story still waits once the probes are done: %v", err)
	}
	story.Close()
}

// AC4 (sto_6edba8de): SlotHolder names who holds the slot (its key and
// class) while it is held, and nobody once it is released.
func TestSlotHolderNamesTheHolder(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	if _, held, err := SlotHolder(t.Context(), ""); err != nil || held {
		t.Fatalf("a slot never taken is held: %v %v", held, err)
	}
	slot, err := AcquireTicket(t.Context(), Ticket{Key: "sto_slow@rev"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	h, held, err := SlotHolder(t.Context(), "")
	if err != nil || !held || h.Key != "sto_slow@rev" || h.Priority != PriorityStory || h.PID != os.Getpid() || h.Since.IsZero() {
		t.Fatalf("AC4: holder %+v held %v: %v", h, held, err)
	}
	if s := h.String(); !strings.Contains(s, "sto_slow@rev") || !strings.Contains(s, "story class") {
		t.Fatalf("AC4: holder named %q", s)
	}
	slot.Close()
	if _, held, err := SlotHolder(t.Context(), ""); err != nil || held {
		t.Fatalf("AC4: a released slot is still held: %v %v", held, err)
	}
	// Looking does not take the slot from a waiter.
	again, err := AcquireTicket(t.Context(), Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

// AC1 (sto_6edba8de): reserving a place again renews its keep from now
// where it stands, and leaves alone a place whose waiter waits on it.
func TestAC1ReserveRenewsAKeptPlaceAndLeavesALiveOneAlone(t *testing.T) {
	t.Setenv(LockDirEnv, t.TempDir())
	prev := QueueKeep
	QueueKeep = time.Minute
	t.Cleanup(func() { QueueKeep = prev })
	for _, key := range []string{"p1", "p2"} {
		if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain, Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	before := trainTickets(t)
	time.Sleep(20 * time.Millisecond)
	if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain, Key: "p2"}); err != nil {
		t.Fatal(err)
	}
	after := trainTickets(t)
	if len(after) != 2 || after[1].Name != before[1].Name || !after[1].Kept.After(before[1].Kept) || !after[0].Kept.Equal(before[0].Kept) {
		t.Fatalf("AC1: renewing p2: before %+v after %+v", before, after)
	}
	slot, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "holder"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() {
		f, err := AcquireTicket(t.Context(), Ticket{Priority: PriorityTrain, Key: "p1"}, 5*time.Second)
		if err == nil {
			f.Close()
		}
		waiting <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if q := trainTickets(t); len(q) == 2 && q[0].Live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("p1's waiter never took its place")
		}
	}
	if err := Reserve(t.Context(), "", Ticket{Priority: PriorityTrain, Key: "p1"}); err != nil {
		t.Fatal(err)
	}
	if q := trainTickets(t); len(q) != 2 || q[0].Name != before[0].Name || !q[0].Live {
		t.Fatalf("AC1: reserving a live waiter's place changed the queue: %+v", q)
	}
	slot.Close()
	if err := <-waiting; err != nil {
		t.Fatal(err)
	}
	if q := trainTickets(t); len(q) != 1 || q[0].Name != before[1].Name {
		t.Fatalf("AC1: after p1 took the slot: %+v", q)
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
