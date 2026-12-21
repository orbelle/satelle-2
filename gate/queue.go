package gate

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// LockDirEnv names an environment variable holding a directory for gate.lock.
// Setting it isolates a test or a nested gate from the host's default cache slot.
const LockDirEnv = "SATELLE_GATE_LOCK"

// ErrQueueWait reports that the gate queue slot stayed busy past its wait bound.
var ErrQueueWait = errors.New("gate queue slot busy")

// QueueWait bounds how long Acquire waits for the host gate slot before
// returning ErrQueueWait so the check records a queue wait instead of hanging.
var QueueWait = time.Minute

// QueueKeep is how long a keyed waiter that gave up at QueueWait keeps its
// place in the queue for its next attempt with the same key. While it is
// away its ticket is skipped by waiters of its own class or a higher one, so
// the slot does not idle for them; a waiter of a lower class waits behind
// it, so story checks cannot take the slot a release train keeps its place
// for between sweeps.
var QueueKeep = 5 * time.Minute

// Priority is a waiter's class in the gate queue: a higher class is served
// before every waiter of a lower class, and within a class in arrival order.
type Priority int

const (
	// PriorityStory is the class of a story's checks.
	PriorityStory Priority = 0
	// PriorityTrain is the class of a release train's gates: it is served
	// ahead of queued story checks so they cannot starve the train.
	PriorityTrain Priority = 1
)

type priorityKey struct{}

// WithPriority returns ctx carrying the gate queue class p for the checks
// run under it (Evaluate, Run, Acquire).
func WithPriority(ctx context.Context, p Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, p)
}

// PriorityOf is the gate queue class ctx carries (PriorityStory by default).
func PriorityOf(ctx context.Context) Priority {
	p, _ := ctx.Value(priorityKey{}).(Priority)
	return p
}

type pressureKey struct{}

// CausePressure is the cause of a check's wait when it exceeded its timeout
// while its host was over its pressure limit: the host, not the tree, was
// slow, so the check runs again instead of rejecting the work.
const CausePressure = "pressure"

// WithPressure returns ctx carrying over, which names the host's pressure
// above its limit ("" while it is under). A check run under it that exceeds
// its timeout while over names one waits (CausePressure) and runs again.
func WithPressure(ctx context.Context, over func() string) context.Context {
	return context.WithValue(ctx, pressureKey{}, over)
}

// MaxPressureWaits is how many timeouts under pressure a check waits out on
// one revision; the next timeout rejects as a timeout, naming the pressure
// on each run, so a gate that hangs (and may raise the pressure itself)
// cannot rerun forever.
const MaxPressureWaits = 2

// pressureWaits counts each check's pressure waits on a revision in this
// process (gate@revision); an outcome other than a pressure wait clears it.
var pressureWaits = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// pressureWaited records one more pressure wait of key and reports whether
// it is within MaxPressureWaits; past it the count starts again.
func pressureWaited(key string) (int, bool) {
	pressureWaits.Lock()
	defer pressureWaits.Unlock()
	n := pressureWaits.n[key] + 1
	if n > MaxPressureWaits {
		delete(pressureWaits.n, key)
		return n, false
	}
	pressureWaits.n[key] = n
	return n, true
}

func pressureCleared(key string) {
	pressureWaits.Lock()
	defer pressureWaits.Unlock()
	delete(pressureWaits.n, key)
}

// pressureSample samples ctx's WithPressure while a check runs.
type pressureSample struct {
	mu          sync.Mutex
	over, total int
	last        string
	stopped     chan struct{}
	finished    chan struct{}
	read        func() string
}

// samplePressure starts sampling ctx's pressure every interval; nil when
// ctx carries none.
func samplePressure(ctx context.Context, every time.Duration) *pressureSample {
	read, _ := ctx.Value(pressureKey{}).(func() string)
	if read == nil {
		return nil
	}
	p := &pressureSample{read: read, stopped: make(chan struct{}), finished: make(chan struct{})}
	go func() {
		defer close(p.finished)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-p.stopped:
				return
			case <-t.C:
				p.take()
			}
		}
	}()
	return p
}

func (p *pressureSample) take() {
	why := p.read()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.total++
	if why != "" {
		p.over++
		p.last = why
	}
}

// stop ends the sampling with a last reading and returns the pressure the
// host was over when it was over for most of the run ("" otherwise).
func (p *pressureSample) stop() string {
	if p == nil {
		return ""
	}
	close(p.stopped)
	<-p.finished
	p.take()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over*2 <= p.total {
		return ""
	}
	return p.last
}

// pressured is what ctx's WithPressure names now ("" for none).
func pressured(ctx context.Context) string {
	if over, _ := ctx.Value(pressureKey{}).(func() string); over != nil {
		return over()
	}
	return ""
}

type queuedKey struct{}

func WithQueued(ctx context.Context, queued func()) context.Context {
	return context.WithValue(ctx, queuedKey{}, queued)
}

func queuedOf(ctx context.Context) func() {
	fn, _ := ctx.Value(queuedKey{}).(func())
	return fn
}

type queueKeyKey struct{}

// WithQueueKey returns ctx carrying key as the queue key of the check
// suites run under it, in place of the item and revision: a waiter whose
// revision changes from one attempt to the next (a release train's
// isolation probe, rebuilt on every sweep) keeps one place by it.
func WithQueueKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, queueKeyKey{}, key)
}

// QueueKeyOf is the queue key ctx carries ("" for none).
func QueueKeyOf(ctx context.Context) string {
	k, _ := ctx.Value(queueKeyKey{}).(string)
	return k
}

// Ticket is one waiter's request for the slot: its class and, for a waiter
// that retries (a check suite on the next sweep), a key that keeps its place
// for QueueKeep after it gives up. An empty key keeps no place.
type Ticket struct {
	Priority Priority
	Key      string
}

type slotDirKey struct{}

// WithSlotDir returns ctx whose check and review slots (Acquire, AcquireResource,
// AcquireReview and their variants) live in dir instead of the process's scope
// (SATELLE_GATE_LOCK or the user cache). An embedded driver, such as a test's,
// then takes slots of its own without changing the process environment. An
// empty dir leaves ctx's scope as it is.
func WithSlotDir(ctx context.Context, dir string) context.Context {
	if strings.TrimSpace(dir) == "" {
		return ctx
	}
	return context.WithValue(ctx, slotDirKey{}, dir)
}

// LockPath returns the lock file for the active slot scope: SATELLE_GATE_LOCK/gate.lock
// when set, otherwise os.UserCacheDir()/satelle/gate.lock. It is the default
// host check slot, shared by command checks that declare no resource.
func LockPath() (string, error) {
	return slotPath(context.Background(), "gate.lock")
}

// ResourceLockPath returns the lock file of a named check resource, beside the
// default host check slot (gate-<resource>.lock). An empty resource is the
// default slot, LockPath.
func ResourceLockPath(resource string) (string, error) {
	return resourceLockPath(context.Background(), resource)
}

// resourceLockPath is ResourceLockPath in ctx's slot scope (WithSlotDir).
func resourceLockPath(ctx context.Context, resource string) (string, error) {
	if resource == "" {
		return slotPath(ctx, "gate.lock")
	}
	if !kernel.ValidResource(resource) {
		return "", fmt.Errorf("invalid gate resource %q", resource)
	}
	return slotPath(ctx, "gate-"+resource+".lock")
}

// slotPath is name in ctx's slot directory (WithSlotDir), else in the
// process's scope.
func slotPath(ctx context.Context, name string) (string, error) {
	if dir, ok := ctx.Value(slotDirKey{}).(string); ok {
		return filepath.Join(dir, name), nil
	}
	if dir := strings.TrimSpace(os.Getenv(LockDirEnv)); dir != "" {
		return filepath.Join(dir, name), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "satelle", name), nil
}

// Acquire takes one slot in the active scope (LockPath). Closing the handle
// (including on crash) releases it. Never lock the ledger while queued or while
// running a check. Waits at most QueueWait before returning ErrQueueWait.
// Its class is the one ctx carries (WithPriority).
func Acquire(ctx context.Context) (*os.File, error) {
	return AcquireTicket(ctx, Ticket{Priority: PriorityOf(ctx)}, QueueWait)
}

// AcquireWithin is Acquire bounded by wait (a non-positive wait bounds only by ctx).
func AcquireWithin(ctx context.Context, wait time.Duration) (*os.File, error) {
	return AcquireTicket(ctx, Ticket{Priority: PriorityOf(ctx)}, wait)
}

// AcquireResource takes the slot of a command check's named resource (the
// default host check slot when resource is empty), waiting at most QueueWait.
// Checks on distinct resources never wait for one another. Its class is the
// one ctx carries (WithPriority).
func AcquireResource(ctx context.Context, resource string) (*os.File, error) {
	return AcquireResourceWithin(ctx, resource, QueueWait)
}

// AcquireResourceWithin is AcquireResource bounded by wait.
func AcquireResourceWithin(ctx context.Context, resource string, wait time.Duration) (*os.File, error) {
	return AcquireResourceTicket(ctx, resource, Ticket{Priority: PriorityOf(ctx)}, wait)
}

// AcquireTicket is Acquire for ticket t, bounded by wait (a non-positive
// wait bounds only by ctx).
func AcquireTicket(ctx context.Context, t Ticket, wait time.Duration) (*os.File, error) {
	return AcquireResourceTicket(ctx, "", t, wait)
}

// AcquireResourceTicket takes resource's slot (the default host check slot
// when resource is empty) for ticket t, bounded by wait (a non-positive wait
// bounds only by ctx). The resource admits one run at a time.
func AcquireResourceTicket(ctx context.Context, resource string, t Ticket, wait time.Duration) (*os.File, error) {
	return AcquireSlot(ctx, resource, 1, t, wait)
}

// QueueWaitError is a queue wait (errors.Is ErrQueueWait): the resource's
// slots stayed busy past the wait bound. It names the resource and how many
// of its slots were busy when the waiter gave up.
type QueueWaitError struct {
	Resource       string
	Busy, Capacity int
	Wait           time.Duration
	Path           string
}

func (e *QueueWaitError) Error() string {
	return fmt.Sprintf("%s: waited %s for %s (%s)", ErrQueueWait, e.Wait, e.Path, e.Slots())
}

func (e *QueueWaitError) Unwrap() error { return ErrQueueWait }

// Slots is the resource and its busy slots in the ledger's terms.
func (e *QueueWaitError) Slots() factory.Slots {
	return factory.Slots{Resource: e.Resource, Busy: e.Busy, Capacity: e.Capacity}
}

// AcquireSlot takes one of the capacity slots of resource (the default host
// check slot when resource is empty) for ticket t, bounded by wait (a
// non-positive wait bounds only by ctx). The first capacity live waiters in
// service order run at once; the next waits until one of them closes its
// handle or its process ends. A capacity below one is one; above
// kernel.MaxCapacity it is that bound.
//
// Waiters are served in order, not by whoever polls first: each takes a
// ticket in the queue directory beside the slot's lock (gate.lock.queue,
// gate-<resource>.lock.queue), numbered in arrival order under a short queue
// lock, and only the first live ticket (highest class, then lowest number)
// may take the slot. A waiter holds a lock on its own ticket while it waits,
// so a ticket whose waiter was cancelled or whose process exited is seen as
// stale and removed, and the next live waiter goes ahead without stalling.
func AcquireSlot(ctx context.Context, resource string, capacity int, t Ticket, wait time.Duration) (*os.File, error) {
	// A cancelled waiter neither queues nor takes the slot.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := resourceLockPath(ctx, resource)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	capacity = kernel.SlotsFor(capacity)
	q := slotQueue(path, capacity)
	if err := os.MkdirAll(q.dir, 0700); err != nil {
		return nil, err
	}
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	mine, err := q.enqueue(ctx, t)
	if err != nil {
		return nil, err
	}
	if queued := queuedOf(ctx); queued != nil {
		queued()
	}
	for {
		// Checked before every attempt: a select whose poll and
		// cancellation fire together may pick the poll.
		if err := ctx.Err(); err != nil {
			q.leave(mine, false)
			return nil, err
		}
		file, err := q.take(ctx, mine, t)
		if err != nil {
			q.leave(mine, false)
			return nil, err
		}
		if file != nil {
			if err := ctx.Err(); err != nil {
				// Cancelled while taking it: its ticket is already
				// removed, so closing the file hands the slot on.
				file.Close()
				return nil, err
			}
			return file, nil
		}
		select {
		case <-ctx.Done():
			q.leave(mine, false)
			return nil, ctx.Err()
		case <-deadline:
			q.leave(mine, t.Key != "")
			var held []Holder
			_ = q.locked(context.Background(), func() (err error) {
				held, err = q.busy()
				return err
			})
			return nil, &QueueWaitError{Resource: resource, Busy: len(held), Capacity: capacity, Wait: wait, Path: path}
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// ReviewLockPaths returns the n review slot files (review-0.lock ...) beside
// the host check slot. They are separate from every check slot: a review run
// never holds or waits on gate.lock.
func ReviewLockPaths(n int) ([]string, error) {
	return reviewLockPaths(context.Background(), n)
}

// reviewLockPaths is ReviewLockPaths in ctx's slot scope (WithSlotDir).
func reviewLockPaths(ctx context.Context, n int) ([]string, error) {
	n = max(n, 1)
	paths := make([]string, n)
	for i := range paths {
		path, err := slotPath(ctx, fmt.Sprintf("review-%d.lock", i))
		if err != nil {
			return nil, err
		}
		paths[i] = path
	}
	return paths, nil
}

// AcquireReview takes one of n review slots ([driver] max_reviewers), so at
// most n judge or approval runs proceed at once on this host. Waits at most
// QueueWait before returning ErrQueueWait.
func AcquireReview(ctx context.Context, n int) (*os.File, error) {
	return AcquireReviewWithin(ctx, n, QueueWait)
}

// AcquireReviewWithin is AcquireReview bounded by wait.
func AcquireReviewWithin(ctx context.Context, n int, wait time.Duration) (*os.File, error) {
	paths, err := reviewLockPaths(ctx, n)
	if err != nil {
		return nil, err
	}
	return acquireAny(ctx, paths, wait)
}

// acquireAny takes the first free lock among paths, polling until one is free,
// ctx ends or wait (when positive) passes.
func acquireAny(ctx context.Context, paths []string, wait time.Duration) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(paths[0]), 0700); err != nil {
		return nil, err
	}
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	for ctx.Err() == nil {
		for _, path := range paths {
			file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
			if err != nil {
				return nil, err
			}
			ok, err := tryLock(file)
			if err != nil {
				file.Close()
				return nil, err
			}
			if ok {
				return file, nil
			}
			file.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline:
			return nil, fmt.Errorf("%w: waited %s for %s", ErrQueueWait, wait, strings.Join(paths, ", "))
		case <-time.After(25 * time.Millisecond):
		}
	}
	return nil, ctx.Err()
}

// queue is the ticket directory of one resource, the lock guarding it and
// the resource's slot files: path itself, then path.1 ... for a capacity
// above one. Each slot's holder is recorded beside it (SLOT.holder).
type queue struct {
	dir, mutex string
	slots      []string
}

func slotQueue(path string, capacity int) queue {
	q := queue{dir: path + ".queue", mutex: path + ".queue.lock", slots: []string{path}}
	for i := 1; i < capacity; i++ {
		q.slots = append(q.slots, fmt.Sprintf("%s.%d", path, i))
	}
	return q
}

func holderPath(slot string) string { return slot + ".holder" }

// ticket is a waiter's place: its file (locked while its waiter waits).
type ticket struct {
	name string
	file *os.File
}

// ticketName orders by class (higher first), then arrival.
type ticketName struct {
	class Priority
	seq   uint64
	key   string // the key's digest, "-" for none
}

func (n ticketName) String() string {
	// 9-class sorts a higher class first; the sequence is zero padded.
	return fmt.Sprintf("%d-%020d-%s.ticket", 9-int(n.class), n.seq, n.key)
}

func parseTicket(name string) (ticketName, bool) {
	base, ok := strings.CutSuffix(name, ".ticket")
	parts := strings.SplitN(base, "-", 3)
	if !ok || len(parts) != 3 {
		return ticketName{}, false
	}
	class, err1 := strconv.Atoi(parts[0])
	seq, err2 := strconv.ParseUint(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return ticketName{}, false
	}
	return ticketName{class: Priority(9 - class), seq: seq, key: parts[2]}, true
}

func keyDigest(key string) string {
	if key == "" {
		return "-"
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// locked runs fn holding the queue lock. It is held only for a few file
// operations, so it is polled briefly rather than waited on blindly.
func (q queue) locked(ctx context.Context, fn func() error) error {
	m, err := os.OpenFile(q.mutex, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer m.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := tryLock(m)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	return fn()
}

// enqueue takes t's place: the place its key kept, when one is free, or a
// new ticket after every other.
func (q queue) enqueue(ctx context.Context, t Ticket) (*ticket, error) {
	var mine *ticket
	err := q.locked(ctx, func() error {
		names, err := q.list()
		if err != nil {
			return err
		}
		key := keyDigest(t.Key)
		var last uint64
		for _, n := range names {
			last = max(last, n.seq)
			if t.Key == "" || n.key != key || n.class != t.Priority || mine != nil {
				continue
			}
			// The place this key kept while its waiter was away, unless
			// another waiter with the key holds it now.
			f, ok, err := q.claim(n.String())
			if err != nil {
				return err
			}
			if ok {
				if err := f.Truncate(0); err != nil {
					f.Close()
					return err
				}
				mine = &ticket{name: n.String(), file: f}
			}
		}
		if mine != nil {
			return nil
		}
		name := ticketName{class: t.Priority, seq: last + 1, key: key}.String()
		f, err := os.OpenFile(filepath.Join(q.dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		if ok, err := tryLock(f); !ok || err != nil {
			f.Close()
			os.Remove(filepath.Join(q.dir, name))
			return cmp.Or(err, fmt.Errorf("gate queue ticket %s is locked", name))
		}
		mine = &ticket{name: name, file: f}
		return nil
	})
	return mine, err
}

// take returns a slot when mine is among the first live tickets and a slot
// is free for it: the waiters ahead of it take the free slots first.
// Stale tickets ahead of it are removed; kept places ahead of it are
// skipped, unless they are of a higher class than t's: those it waits
// behind, as it would behind their waiters.
func (q queue) take(ctx context.Context, mine *ticket, t Ticket) (*os.File, error) {
	var took *os.File
	err := q.locked(ctx, func() error {
		names, err := q.list()
		if err != nil {
			return err
		}
		ahead := 0
		for _, n := range names {
			name := n.String()
			if name == mine.name {
				slot, at, err := q.free(ahead)
				if err != nil || slot == nil {
					return err
				}
				took = slot
				mine.file.Close()
				q.hold(at, t)
				return os.Remove(filepath.Join(q.dir, name))
			}
			f, free, err := q.claim(name)
			if err != nil {
				return err
			}
			if !free {
				if ahead++; ahead >= len(q.slots) {
					return nil // as many live waiters ahead as slots
				}
				continue
			}
			// Its waiter is gone: a place kept within QueueKeep is skipped,
			// any other ticket (cancelled, crashed, expired) is removed.
			kept := keptUntil(f)
			f.Close()
			if time.Now().Before(kept) {
				if n.class > t.Priority {
					// A higher class keeps this place: wait behind it.
					if ahead++; ahead >= len(q.slots) {
						return nil
					}
				}
				continue
			}
			if err := os.Remove(filepath.Join(q.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		// mine is missing (removed by hand): queue again at the back.
		again, err := q.renew(mine)
		if err != nil {
			return err
		}
		*mine = *again
		return nil
	})
	return took, err
}

// free takes a free slot when more are free than the ahead waiters before
// it will take, returning it locked with its index (nil when none is left
// for it). The caller holds the queue lock.
func (q queue) free(ahead int) (*os.File, int, error) {
	var free []*os.File
	var at []int
	closeAll := func(fs []*os.File) {
		for _, f := range fs {
			f.Close()
		}
	}
	for i, path := range q.slots {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			closeAll(free)
			return nil, 0, err
		}
		ok, err := tryLock(f)
		if err != nil || !ok {
			f.Close()
			if err != nil {
				closeAll(free)
				return nil, 0, err
			}
			continue
		}
		free, at = append(free, f), append(at, i)
	}
	if len(free) <= ahead {
		closeAll(free)
		return nil, 0, nil
	}
	closeAll(free[1:])
	return free[0], at[0], nil
}

// busy lists the holders of q's taken slots in slot order. A slot taken
// outside the queue (no record) is held by an unknown waiter. The caller
// holds the queue lock, so looking never makes a slot seem taken to a
// waiter that tries it at the same moment.
func (q queue) busy() ([]Holder, error) {
	var out []Holder
	for _, path := range q.slots {
		f, err := os.OpenFile(path, os.O_RDWR, 0600)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ok, err := tryLock(f)
		f.Close()
		if err != nil {
			return nil, err
		}
		if ok {
			continue
		}
		var h Holder
		if b, err := os.ReadFile(holderPath(path)); err == nil {
			_ = json.Unmarshal(b, &h)
		}
		out = append(out, h)
	}
	return out, nil
}

// renew re-creates a lost ticket at the back of the queue. The caller holds
// the queue lock.
func (q queue) renew(mine *ticket) (*ticket, error) {
	n, _ := parseTicket(mine.name)
	names, err := q.list()
	if err != nil {
		return nil, err
	}
	for _, o := range names {
		n.seq = max(n.seq, o.seq)
	}
	n.seq++
	mine.file.Close()
	name := n.String()
	f, err := os.OpenFile(filepath.Join(q.dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if ok, err := tryLock(f); !ok || err != nil {
		f.Close()
		return nil, cmp.Or(err, fmt.Errorf("gate queue ticket %s is locked", name))
	}
	return &ticket{name: name, file: f}, nil
}

// leave gives up mine: it keeps its place for QueueKeep when keep is set
// (a keyed waiter that timed out), else its ticket is removed.
func (q queue) leave(mine *ticket, keep bool) {
	// Leaving must not depend on a cancelled context.
	_ = q.locked(context.Background(), func() error {
		if keep && QueueKeep > 0 {
			_, err := mine.file.WriteString(time.Now().Add(QueueKeep).UTC().Format(time.RFC3339Nano))
			if mine.file.Close() == nil && err == nil {
				return nil
			}
		}
		mine.file.Close() // before removing: Windows removes no open file
		return os.Remove(filepath.Join(q.dir, mine.name))
	})
}

// Reserve takes ticket t's place in resource's queue (the default host check
// slot when resource is empty) without waiting: the place is kept for
// QueueKeep as if its waiter had just given up, so the waiter that asks
// later with t's key (AcquireResourceTicket) takes it, and waiters of a
// lower class wait behind it meanwhile. A key's existing place is kept
// where it is: renewed for QueueKeep from now when its waiter is away, left
// alone while its waiter waits on it. A release train reserves the places
// of its isolation probes before the first runs, and renews them while
// earlier probes run, so a story check does not take the slot between two
// probes. Only a keyed ticket keeps a place.
func Reserve(ctx context.Context, resource string, t Ticket) error {
	if t.Key == "" {
		return errors.New("only a keyed ticket keeps a place in the gate queue")
	}
	if QueueKeep <= 0 {
		return nil
	}
	path, err := resourceLockPath(ctx, resource)
	if err != nil {
		return err
	}
	q := slotQueue(path, 1)
	if err := os.MkdirAll(q.dir, 0700); err != nil {
		return err
	}
	return q.locked(ctx, func() error {
		names, err := q.list()
		if err != nil {
			return err
		}
		key := keyDigest(t.Key)
		var last uint64
		var f *os.File
		for _, n := range names {
			last = max(last, n.seq)
			if n.key != key || n.class != t.Priority || f != nil {
				continue
			}
			claimed, free, err := q.claim(n.String())
			if err != nil {
				return err
			}
			if !free {
				if _, err := os.Stat(filepath.Join(q.dir, n.String())); err == nil {
					return nil
				}
				continue
			}
			f = claimed
		}
		if f == nil {
			name := ticketName{class: t.Priority, seq: last + 1, key: key}.String()
			f, err = os.OpenFile(filepath.Join(q.dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
			if err != nil {
				return err
			}
			if ok, err := tryLock(f); !ok || err != nil {
				f.Close()
				os.Remove(filepath.Join(q.dir, name))
				return cmp.Or(err, fmt.Errorf("gate queue ticket %s is locked", name))
			}
		}
		defer f.Close()
		if err := f.Truncate(0); err != nil {
			return err
		}
		_, err = f.WriteAt([]byte(time.Now().Add(QueueKeep).UTC().Format(time.RFC3339Nano)), 0)
		return err
	})
}

// Forget removes the place key keeps in resource's queue while its waiter
// is away (a reservation no longer needed). A waiter that holds the place
// now keeps it.
func Forget(ctx context.Context, resource, key string) error {
	if key == "" {
		return nil
	}
	path, err := resourceLockPath(ctx, resource)
	if err != nil {
		return err
	}
	q := slotQueue(path, 1)
	digest := keyDigest(key)
	err = q.locked(context.Background(), func() error {
		names, err := q.list()
		if err != nil {
			return err
		}
		for _, n := range names {
			if n.key != digest {
				continue
			}
			f, free, err := q.claim(n.String())
			if err != nil {
				return err
			}
			if !free {
				continue
			}
			f.Close() // before removing: Windows removes no open file
			if err := os.Remove(filepath.Join(q.dir, n.String())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Holder is who took a slot: its waiter's class and key, its process and
// when it took it.
type Holder struct {
	Priority Priority  `json:"priority"`
	Key      string    `json:"key,omitempty"`
	PID      int       `json:"pid"`
	Since    time.Time `json:"since"`
}

// String names the holder in plain words: its key (the item and revision
// whose checks hold the slot), else its process.
func (h Holder) String() string {
	class := "story"
	if h.Priority >= PriorityTrain {
		class = "train"
	}
	who := cmp.Or(h.Key, fmt.Sprintf("an unkeyed waiter (pid %d)", h.PID))
	return fmt.Sprintf("%s (%s class, since %s)", who, class, h.Since.UTC().Format(time.RFC3339))
}

// hold records t as the holder of slot at. The record is advisory:
// SlotHolders trusts it only while the slot is taken.
func (q queue) hold(at int, t Ticket) {
	b, _ := json.Marshal(Holder{Priority: t.Priority, Key: t.Key, PID: os.Getpid(), Since: time.Now().UTC()})
	_ = os.WriteFile(holderPath(q.slots[at]), b, 0600)
}

// SlotHolder reports who holds resource's slot (the default host check
// slot when resource is empty): false when it is free. A slot taken
// outside the queue (no record) is held by an unknown waiter.
func SlotHolder(ctx context.Context, resource string) (Holder, bool, error) {
	held, err := SlotHolders(ctx, resource, 1)
	if err != nil || len(held) == 0 {
		return Holder{}, false, err
	}
	return held[0], true, nil
}

// SlotHolders lists who holds the busy slots of resource with capacity
// slots (the default host check slot when resource is empty), in slot
// order: none when every slot is free.
func SlotHolders(ctx context.Context, resource string, capacity int) ([]Holder, error) {
	path, err := resourceLockPath(ctx, resource)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	q := slotQueue(path, kernel.SlotsFor(capacity))
	var held []Holder
	err = q.locked(context.Background(), func() (err error) {
		held, err = q.busy()
		return err
	})
	return held, err
}

// Queued is one ticket in a slot's queue: its class, its place (arrival
// number), its key's digest ("-" for none), its name, whether its waiter is
// waiting now and, for a place kept while its waiter is away, until when.
type Queued struct {
	Name     string
	Priority Priority
	Seq      uint64
	Key      string
	Live     bool
	Kept     time.Time
}

// KeyDigest is the digest a key's tickets carry in their names (Queued.Key).
func KeyDigest(key string) string { return keyDigest(key) }

// Queue lists resource's queue (the default host check slot when resource
// is empty) in service order.
func Queue(ctx context.Context, resource string) ([]Queued, error) {
	path, err := resourceLockPath(ctx, resource)
	if err != nil {
		return nil, err
	}
	q := slotQueue(path, 1)
	var out []Queued
	err = q.locked(context.Background(), func() error {
		names, err := q.list()
		if err != nil {
			return err
		}
		for _, n := range names {
			f, free, err := q.claim(n.String())
			if err != nil {
				return err
			}
			e := Queued{Name: n.String(), Priority: n.class, Seq: n.seq, Key: n.key, Live: !free}
			if free {
				e.Kept = keptUntil(f)
				f.Close()
			} else if _, err := os.Stat(filepath.Join(q.dir, n.String())); err != nil {
				continue // gone meanwhile
			}
			out = append(out, e)
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return out, err
}

// claim locks ticket name if no waiter holds it. A free ticket's file is
// returned open and locked; the caller closes it.
func (q queue) claim(name string) (*os.File, bool, error) {
	f, err := os.OpenFile(filepath.Join(q.dir, name), os.O_RDWR, 0600)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	ok, err := tryLock(f)
	if err != nil || !ok {
		f.Close()
		return nil, false, err
	}
	return f, true, nil
}

// keptUntil is when a kept place ends (zero for a ticket that keeps none).
func keptUntil(f *os.File) time.Time {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return time.Time{}
	}
	b, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil {
		return time.Time{}
	}
	at, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
	return at
}

// list returns the queue's tickets in service order.
func (q queue) list() ([]ticketName, error) {
	entries, err := os.ReadDir(q.dir)
	if err != nil {
		return nil, err
	}
	var names []ticketName
	for _, e := range entries {
		if n, ok := parseTicket(e.Name()); ok {
			names = append(names, n)
		}
	}
	slices.SortFunc(names, func(a, b ticketName) int {
		return cmp.Or(cmp.Compare(b.class, a.class), cmp.Compare(a.seq, b.seq))
	})
	return names, nil
}
