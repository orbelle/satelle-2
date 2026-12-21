package hub

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

// watchInterval is how often the head watcher probes the store for a commit
// made by another process on the host (the CLI, hooks), which no in-process
// signal announces.
var watchInterval = 200 * time.Millisecond

// changeFallback is how often the head watcher probes the head when a
// change announcer (Server.Changes) wakes it, should a notice ever be lost.
const changeFallback = 5 * time.Second

// headWatch is a hub process's one view of a ledger and its one head
// watcher. Every request reads the head through view (one full load per new
// head, not one per request); every long poll waits on the view's Moved
// signal, which the first reader of a new head raises. The watcher runs only
// while a long poll waits: it probes the head on a commit this process makes
// and every watchInterval, and stops when the last poll returns.
type headWatch struct {
	view *factory.LedgerView

	mu      sync.Mutex
	waiters int
	running bool
	changes func() <-chan struct{}
	probe   time.Duration
	runs    atomic.Uint64 // watcher starts, for tests
	encodes atomic.Uint64
	// activeEncodes counts the active folds encoded: one per head served.
	activeEncodes atomic.Uint64

	derivedFor *factory.State
	derived    *derived

	leasedFor  *factory.State
	leasedWith factory.Expiries
	leased     *factory.State

	// fresh is the state last read at the head with the change notice that
	// was current before that read: while no notice has come since, and for
	// at most changeFallback, a read is served from it without probing the
	// store (no Postgres round trip, nothing under the view's mutex).
	fresh atomic.Pointer[freshHead]

	marks     map[markKey]*headMark
	markOrder []markKey
}

type markKey struct {
	seq       uint64
	integrity string
}

type headMark struct {
	header         map[string]string
	active, pinned string
}

const headMarks = 64

func markOf(s *factory.State, keep map[string]bool, pinned []uint64) *headMark {
	ids := slices.Sorted(maps.Keys(keep))
	var active, pins []byte
	for _, id := range ids {
		active = append(append(active, id...), '\n')
	}
	for _, seq := range pinned {
		pins = append(strconv.AppendUint(pins, seq, 10), '\n')
	}
	a, p := sha256.Sum256(active), sha256.Sum256(pins)
	return &headMark{header: factory.HeaderDigests(s), active: hex.EncodeToString(a[:]), pinned: hex.EncodeToString(p[:])}
}

func (w *headWatch) mark(s *factory.State, d *derived) *headMark {
	d.markOnce.Do(func() {
		keep, pinned := d.sets(s)
		d.mark = markOf(s, keep, pinned)
		k := markKey{s.Sequence, s.Integrity}
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.marks == nil {
			w.marks = map[markKey]*headMark{}
		}
		if _, ok := w.marks[k]; !ok {
			w.markOrder = append(w.markOrder, k)
		}
		w.marks[k] = d.mark
		for len(w.markOrder) > headMarks {
			delete(w.marks, w.markOrder[0])
			w.markOrder = w.markOrder[1:]
		}
	})
	return d.mark
}

func (w *headWatch) markAt(seq uint64, integrity string) *headMark {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.marks[markKey{seq, integrity}]
}

type freshHead struct {
	state   *factory.State
	changed <-chan struct{}
	at      time.Time
}

func (w *headWatch) withExpiries(f *factory.Factory, s *factory.State) (*factory.State, error) {
	if s == nil {
		return s, nil
	}
	x, err := f.Expiries()
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.leasedFor == s && maps.EqualFunc(w.leasedWith, x, sameExpiry) {
		return w.leased, nil
	}
	w.leasedFor, w.leasedWith, w.leased = s, x, factory.Overlaid(s, x)
	return w.leased, nil
}

func sameExpiry(a, b factory.Expiry) bool {
	return a.Epoch == b.Epoch && a.Until == b.Until && a.Renewed == b.Renewed && a.Version == b.Version && a.Commit == b.Commit && a.Report == b.Report && a.Host == b.Host
}

type derived struct {
	sealOnce, activeOnce, setOnce, markOnce sync.Once
	sealOne                                 *factory.State
	active                                  *ActiveFold
	keep                                    map[string]bool
	pinned                                  []uint64
	mark                                    *headMark

	mu      sync.Mutex
	changes map[changesKey]*sharedChanges
}

type changesKey struct {
	after uint64
	kept  string
}

type sharedChanges struct {
	once    sync.Once
	changes *ActiveChanges
}

// sets is the head's active set and pinned events, derived once per head.
func (d *derived) sets(s *factory.State) (map[string]bool, []uint64) {
	d.setOnce.Do(func() { d.keep, d.pinned = factory.ActiveSet(s), factory.Pinned(s) })
	return d.keep, d.pinned
}

func (w *headWatch) of(s *factory.State) *derived {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.derivedFor != s {
		w.derivedFor, w.derived = s, &derived{}
	}
	return w.derived
}

func (w *headWatch) sealOne(s *factory.State) *factory.State {
	d := w.of(s)
	d.sealOnce.Do(func() {
		c := factory.Resealed(s, 1)
		c.Events = nil
		d.sealOne = c
	})
	return d.sealOne
}

func (w *headWatch) active(s *factory.State) *ActiveFold {
	d := w.of(s)
	w.mark(s, d)
	d.activeOnce.Do(func() {
		keep, pinned := d.sets(s)
		a := activeFoldWith(s, keep, pinned)
		if a.encode() == nil {
			w.activeEncodes.Add(1)
		}
		d.active = a
	})
	return d.active
}

func (w *headWatch) activeChanges(s *factory.State, after uint64, kept string) *ActiveChanges {
	d := w.of(s)
	m := w.mark(s, d)
	var at *headMark
	if kept != "" {
		if at = w.markAt(after, kept); at == nil {
			kept = ""
		}
	}
	key := changesKey{after, kept}
	d.mu.Lock()
	if d.changes == nil {
		d.changes = map[changesKey]*sharedChanges{}
	}
	shared := d.changes[key]
	if shared == nil {
		shared = &sharedChanges{}
		d.changes[key] = shared
	}
	d.mu.Unlock()
	shared.once.Do(func() {
		touched, known := w.view.ChangedSince(s, after)
		if !known {
			return
		}
		c := changesOf(s, after, touched, d.keep, d.pinned)
		c.keep(m, at)
		if c.encode() == nil {
			w.encodes.Add(1)
		}
		shared.changes = c
	})
	return shared.changes
}

func (w *headWatch) activeIntegrity(s *factory.State) string {
	if s.Seal == factory.SealVersion {
		return s.Integrity
	}
	return w.active(s).State.Integrity
}

func (w *headWatch) integrity(s *factory.State, proto int) string {
	if proto < 2 {
		return w.sealOne(s).Integrity
	}
	return s.Integrity
}

func (w *headWatch) fold(s *factory.State, proto int) *factory.State {
	if proto < 2 {
		return w.sealOne(s)
	}
	c := *s
	c.Events = nil
	return &c
}

func (w *headWatch) snapshot(s *factory.State, proto int) *factory.State {
	if proto < 2 {
		c := *w.sealOne(s)
		c.Events = s.Events
		return &c
	}
	return s
}

var watches sync.Map // *factory.LedgerView -> *headWatch

func (h Server) watch() *headWatch { return watchOf(h.Factory, h.Changes, h.Probe) }

func watchOf(f *factory.Factory, changes func() <-chan struct{}, probe time.Duration) *headWatch {
	v := factory.View(f)
	found, ok := watches.Load(v)
	if !ok {
		found, _ = watches.LoadOrStore(v, &headWatch{view: v})
	}
	w := found.(*headWatch)
	if changes != nil || probe != 0 {
		w.mu.Lock()
		if changes != nil {
			w.changes = changes
		}
		if probe != 0 {
			w.probe = probe
		}
		w.mu.Unlock()
	}
	return w
}

// current is the verified State at the head; a new head wakes every poll.
// With a change announcer (Server.Changes) it is the state last read, while
// no change has been announced since that read began: a read then does no
// round trip to the store.
func (w *headWatch) current() (*factory.State, error) {
	w.mu.Lock()
	changes := w.changes
	w.mu.Unlock()
	if f := w.fresh.Load(); f != nil && changes != nil && time.Since(f.at) < changeFallback && changes() == f.changed {
		// The same notice channel: the announcer still watches the same
		// factory (a replaced factory announces on another) and has
		// announced nothing since the state was read.
		select {
		case <-f.changed:
		default:
			// A commit this process made is installed in the view itself.
			if _, latest := w.view.Moved(); latest != nil && latest != f.state {
				return w.latest()
			}
			return f.state, nil
		}
	}
	return w.latest()
}

// latest probes the store's head and returns the verified State at it: for
// a request that must see its own commit.
func (w *headWatch) latest() (*factory.State, error) {
	w.mu.Lock()
	changes := w.changes
	w.mu.Unlock()
	var changed <-chan struct{}
	if changes != nil {
		changed = changes() // taken before the probe: a change during it is not missed
	}
	at := time.Now()
	s, err := w.view.Current()
	if err == nil && changed != nil {
		w.fresh.Store(&freshHead{state: s, changed: changed, at: at})
	}
	return s, err
}

// wait blocks until the head is no longer at after, the deadline passes or
// ctx ends. It reads nothing from the store itself: it returns the state the
// view loaded for a new head, or s (or the view's newer state) at the
// deadline.
func (w *headWatch) wait(ctx context.Context, after uint64, s *factory.State, deadline time.Time) (*factory.State, error) {
	moved, latest := w.view.Moved()
	if latest != nil && latest.Sequence != after {
		return latest, nil
	}
	w.enter()
	defer w.leave()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-Draining(ctx):
			if latest != nil {
				return latest, nil
			}
			return s, nil
		case <-timer.C:
			if latest != nil {
				return latest, nil
			}
			return s, nil
		case <-moved:
			moved, latest = w.view.Moved()
			if latest.Sequence != after {
				return latest, nil
			}
		}
	}
}

func (w *headWatch) enter() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.waiters++
	if !w.running {
		w.running = true
		w.runs.Add(1)
		go w.run()
	}
}

func (w *headWatch) leave() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.waiters--
}

// idle reports whether no poll waits, and if so marks the watcher stopped.
func (w *headWatch) idle() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.waiters == 0 {
		w.running = false
		return true
	}
	return false
}

// Running reports whether the head watcher runs.
func (w *headWatch) Running() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

func (w *headWatch) run() {
	reqtrace.Detach()
	for {
		w.mu.Lock()
		changes, probe := w.changes, w.probe
		w.mu.Unlock()
		interval := cmp.Or(probe, watchInterval)
		var changed <-chan struct{}
		if changes != nil {
			interval, changed = cmp.Or(probe, changeFallback), changes()
		}
		// Take the signals before probing, so a commit during the probe is
		// not missed.
		commits := w.view.Commits()
		_, _ = w.view.Current() // a new head wakes the polls; an error leaves them to time out
		timer := time.NewTimer(interval)
		select {
		case <-commits:
		case <-changed:
		case <-timer.C:
		}
		timer.Stop()
		if w.idle() {
			return
		}
	}
}

func (h Server) Current() (*factory.State, error) {
	w := h.watch()
	s, err := w.current()
	if err != nil {
		return s, err
	}
	return w.withExpiries(h.Factory, s)
}

func (h Server) Verified() (*factory.State, error) {
	w := h.watch()
	s, err := w.view.Verified()
	if s == nil {
		return s, err
	}
	leased, lerr := w.withExpiries(h.Factory, s)
	if lerr != nil {
		return s, cmp.Or(err, lerr)
	}
	return leased, err
}

func (h Server) WaitHead(ctx context.Context, after uint64, until time.Time) (*factory.State, error) {
	w := h.watch()
	s, err := w.current()
	if err == nil && s.Sequence == after {
		held := reqtrace.Time(reqtrace.Held)
		s, err = w.wait(ctx, after, s, until)
		held()
	}
	if err != nil {
		return s, err
	}
	return w.withExpiries(h.Factory, s)
}
