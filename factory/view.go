package factory

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
)

// LedgerView keeps the verified State at a store's head in memory for a
// process that serves it many times (the hub, SPEC 7 and appendix D). Each
// Current reads only the head: the state file's identity, size and
// modification time for the file store, the head row's sequence and hash for
// any other store. Only when the head has moved does it read the store again:
// the whole file for the file store, which holds the chain and the state in
// one document, and only the events after its cached head, verified onto
// its chain, for any other store. A head that does not extend the cached
// chain (a ledger restored from a backup, another ledger, a changed event)
// is never spliced onto it: the view drops its chain and loads and verifies
// the store whole, as Snapshot does, so the hub serves what the store holds
// and the sync protocol refuses a replica ahead of it as diverged.
//
// The States it returns are shared by every caller and must not be changed.
type LedgerView struct {
	store LedgerStore
	file  string // the file store's state.json; "" for any other store
	key   any    // the store's key for in-process commit signals

	mu     sync.Mutex
	state  *State // the verified State at head
	head   Head
	events []Event
	at     stamp         // the head probe the cached state was read at
	moved  chan struct{} // closed when a new state is loaded

	fault   error
	faultAt stamp
	steps   []viewStep
	history *historyScan

	probes, loads, own, catchUps atomic.Uint64
}

// stamp is a head probe: the state file's FileInfo for the file store; the
// head, seal and hub ID of LoadHead for any other store.
type stamp struct {
	info      os.FileInfo
	head      Head
	integrity string
	hub       string
}

func (a stamp) same(b stamp) bool {
	if a.info != nil || b.info != nil {
		return a.info != nil && b.info != nil && os.SameFile(a.info, b.info) &&
			a.info.ModTime().Equal(b.info.ModTime()) && a.info.Size() == b.info.Size()
	}
	return a.head == b.head && a.integrity == b.integrity && a.hub == b.hub
}

var views struct {
	sync.Mutex
	m map[any]*LedgerView
}

// View is this process's one LedgerView of f's ledger, shared by every
// Factory value that names the same store.
func View(f *Factory) *LedgerView {
	store := f.ledger()
	key, ok := ledgerKey(store)
	if !ok {
		key = f // a store that cannot be a map key: one view per Factory
	}
	views.Lock()
	defer views.Unlock()
	if v := views.m[key]; v != nil {
		return v
	}
	v := newView(store, key)
	if views.m == nil {
		views.m = map[any]*LedgerView{}
	}
	views.m[key] = v
	return v
}

// NewLedgerView is a view of store of its own, not shared with View.
func NewLedgerView(store LedgerStore) *LedgerView {
	key, _ := ledgerKey(store)
	return newView(store, key)
}

func newView(store LedgerStore, key any) *LedgerView {
	v := &LedgerView{store: store, key: key, moved: make(chan struct{})}
	if fs, ok := store.(*FileStore); ok {
		v.file = fs.path()
	}
	return v
}

// Probes counts the head reads the view made; Loads counts the reads beyond
// the head: a whole file, or a catch-up after the cached head.
func (v *LedgerView) Probes() uint64 { return v.probes.Load() }
func (v *LedgerView) Loads() uint64  { return v.loads.Load() }

func (v *LedgerView) Own() uint64 { return v.own.Load() }

// HistoryScanned counts the events the view's history scan has consumed
// (Pinned, ActiveSet and the waiting deferrals of its heads): each event
// once, when the first head carrying it is asked for them.
func (v *LedgerView) HistoryScanned() uint64 {
	v.mu.Lock()
	sc := v.history
	v.mu.Unlock()
	if sc == nil {
		return 0
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.fold.scanned
}

// Moved returns a channel closed when the view next loads a new state, and
// the state it holds now (nil before its first load).
func (v *LedgerView) Moved() (<-chan struct{}, *State) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.moved, v.state
}

// Commits returns a channel closed at the next commit this process makes
// to the view's store, by any Factory value (a command through the hub, the
// driver in the same process); nil when the store cannot be signalled.
func (v *LedgerView) Commits() <-chan struct{} {
	if v.key == nil {
		return nil
	}
	return commitSignal(v.key)
}

// Current returns the verified State at the store's head, reading only the
// head while it has not moved.
func (v *LedgerView) Current() (*State, error) {
	v.probes.Add(1)
	if v.file == "" && headMovesWithState(v.store) {
		// The head probe is a round trip to the store: made outside the
		// mutex, so that readers never queue behind one another's IO. Only
		// a head that moved takes the mutex to load.
		v.mu.Lock()
		cached, at := v.state, v.head
		v.mu.Unlock()
		if cached != nil {
			if head, err := probeHead(v.store); err == nil && head == at {
				return cached, nil
			}
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file != "" {
		return v.currentFile()
	}
	return v.currentStore()
}

func (v *LedgerView) Verified() (*State, error) {
	s, err := v.Current()
	if err == nil {
		return s, nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state, err
}

func (v *LedgerView) currentFile() (*State, error) {
	info, err := os.Stat(v.file)
	if err != nil {
		// Report what loading reports (a missing or unreadable ledger); a
		// ledger published since the probe is served, and cached at the next.
		v.loads.Add(1)
		s, _, err := (&FileStore{Dir: filepath.Dir(v.file)}).loadFull()
		return s, err
	}
	at := stamp{info: info}
	if v.state != nil && at.same(v.at) {
		return v.state, nil
	}
	if v.fault != nil && at.same(v.faultAt) {
		return nil, v.fault
	}
	// Probed before the read: a file replaced meanwhile is read again at the
	// next probe, never cached under a newer probe than it was read at.
	v.loads.Add(1)
	s, head, err := (&FileStore{Dir: filepath.Dir(v.file)}).loadFull()
	if err != nil {
		v.fault, v.faultAt = err, at
		return nil, err
	}
	// The file holds the whole chain, verified by loadFull: whether or not it
	// extends the cached chain, it is the state at the store's head.
	return v.install(s, head, at), nil
}

func (v *LedgerView) currentStore() (*State, error) {
	if v.state != nil && headMovesWithState(v.store) {
		if head, err := probeHead(v.store); err == nil && head == v.head {
			return v.state, nil
		}
	}
	if s := v.catchUp(); s != nil {
		return s, nil
	}
	head, sealed, err := v.store.LoadHead()
	if err != nil {
		return nil, err
	}
	at := stamp{head: head, integrity: sealed.Integrity, hub: sealed.HubID}
	if v.state != nil && at.same(v.at) {
		return v.state, nil
	}
	if v.state != nil && sealed.HubID == v.state.HubID && head.Seq >= v.head.Seq {
		v.loads.Add(1)
		newer, err := readTo(v.store, v.head.Seq, head)
		if err != nil {
			return nil, err
		}
		if s := v.onto(sealed, newer, head); s != nil {
			return v.install(s, head, at), nil
		}
	}
	// No cached chain, or a head that does not extend it: read the
	// chain whole, verified below as Snapshot verifies it.
	v.loads.Add(1)
	chain, err := readTo(v.store, 0, head)
	if err != nil {
		return nil, err
	}
	sealed.Events = slices.Clip(chain)
	if err := verifyLoaded(sealed, head); err != nil {
		return nil, err
	}
	v.events = chain
	return v.install(sealed, head, at), nil
}

// catchUp moves the cached state to the store's head from the events and
// the item rows changed since its head (ChangeReader), when another process
// committed: nil when the store cannot name them, and the view loads whole.
// Called with v.mu held.
func (v *LedgerView) catchUp() *State {
	cr, ok := v.store.(ChangeReader)
	if !ok || v.state == nil || v.state.Seal != SealVersion {
		return nil
	}
	head, header, touched, rows, err := cr.LoadChanges(v.head)
	if err != nil || head.Seq <= v.head.Seq {
		return nil
	}
	newer, err := readTo(v.store, v.head.Seq, head)
	if err != nil || verifyOnto(v.head, newer) != nil {
		return nil
	}
	chain := append(v.events, newer...)
	s := caughtUp(v.state, head, header, touched, rows, slices.Clip(chain))
	if s == nil {
		return nil
	}
	v.events = chain
	v.catchUps.Add(1)
	return v.installTouched(s, head, stamp{head: head, integrity: s.Integrity, hub: s.HubID}, touched, true)
}

// CatchUps counts the heads the view reached from the rows changed since
// its head, not a whole load.
func (v *LedgerView) CatchUps() uint64 { return v.catchUps.Load() }

func (v *LedgerView) onto(sealed *State, newer []Event, head Head) *State {
	if verifyOnto(v.head, newer) != nil {
		return nil
	}
	chain := append(v.events, newer...)
	if HeadOf(chain) != head {
		return nil
	}
	sealed.Events, sealed.scanned = slices.Clip(chain), v.state.scanned
	if verifyState(sealed, head) != nil {
		sealed.scanned = eventScan{}
		return nil
	}
	v.events = chain
	return sealed
}

func (v *LedgerView) install(s *State, head Head, at stamp) *State {
	return v.installTouched(s, head, at, nil, false)
}

func (v *LedgerView) installTouched(s *State, head Head, at stamp, touched []string, known bool) *State {
	if s.obs == nil {
		s.obs = ObservationLogOf(v.store)
	}
	v.record(s, touched, known)
	if v.history == nil {
		v.history = newHistoryScan()
	}
	s.history = v.history.historyOf(s)
	v.state, v.head, v.at, v.fault = s, head, at, nil
	close(v.moved)
	v.moved = make(chan struct{})
	return s
}

// ledgerKey identifies a store across Factory values in this process: the
// file store by its directory, any other store by its own value.
func ledgerKey(store LedgerStore) (any, bool) {
	switch s := store.(type) {
	case *FileStore:
		return newFileKey(s.Dir), true
	case *heldFile:
		return newFileKey(s.fs.Dir), true
	}
	if store == nil || !reflect.TypeOf(store).Comparable() {
		return nil, false
	}
	return store, true
}

type fileKey string

func newFileKey(dir string) fileKey {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return fileKey(filepath.Clean(dir))
}

var commits struct {
	sync.Mutex
	m map[any]chan struct{}
}

func commitSignal(key any) <-chan struct{} {
	commits.Lock()
	defer commits.Unlock()
	if commits.m == nil {
		commits.m = map[any]chan struct{}{}
	}
	ch := commits.m[key]
	if ch == nil {
		ch = make(chan struct{})
		commits.m[key] = ch
	}
	return ch
}

// notifyCommit wakes whoever waits on a commit to store in this process.
func notifyCommit(store LedgerStore) {
	key, ok := ledgerKey(store)
	if !ok {
		return
	}
	commits.Lock()
	defer commits.Unlock()
	if ch := commits.m[key]; ch != nil {
		close(ch)
		delete(commits.m, key)
	}
}

func wrote(key any, expected Head, events []Event, sealed *State, info os.FileInfo) {
	views.Lock()
	v := views.m[key]
	views.Unlock()
	if v == nil || info == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file == "" || v.state == nil || v.fault != nil || v.head != expected || verifyOnto(v.head, events) != nil {
		return
	}
	s := *sealed
	s.Events = append(slices.Clip(v.state.Events), events...)
	s.origin, s.clock, s.entropy, s.upgraded, s.reduced = Origin{}, nil, nil, false, nil
	s.obs = fileLog{filepath.Join(filepath.Dir(v.file), "observations")}
	head := HeadOf(s.Events)
	if s.Sequence != head.Seq {
		return
	}
	v.own.Add(1)
	if sealed.vouch != nil {
		v.installTouched(&s, head, stamp{info: info}, sealed.vouch.touched, true)
		return
	}
	v.install(&s, head, stamp{info: info})
}

func heldWrote(key any, expected Head, events []Event, sealed *State) {
	if sealed == nil || sealed.vouch == nil {
		return
	}
	views.Lock()
	v := views.m[key]
	views.Unlock()
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.file != "" || v.state == nil || v.state.HubID != sealed.HubID || v.head != expected || verifyOnto(v.head, events) != nil {
		return
	}
	s, err := v.successor(sealed)
	if err != nil {
		return
	}
	chain := append(v.events, events...)
	head := HeadOf(chain)
	if s.Sequence != head.Seq {
		return
	}
	v.events, s.Events = chain, slices.Clip(chain)
	v.own.Add(1)
	v.installTouched(s, head, stamp{head: head, integrity: s.Integrity, hub: s.HubID}, sealed.vouch.touched, true)
}

func (v *LedgerView) successor(sealed *State) (*State, error) {
	header := *sealed
	header.Items, header.Events, header.Manifest = nil, nil, nil
	b, err := json.Marshal(&header)
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	s.Items, s.Manifest, s.scanned = maps.Clone(v.state.Items), maps.Clone(sealed.Manifest), v.state.scanned
	if s.Items == nil {
		s.Items = map[string]*Item{}
	}
	for _, id := range sealed.vouch.touched {
		it, held := sealed.Items[id]
		switch {
		case !held:
			delete(s.Items, id)
		case it == nil:
			s.Items[id] = nil
		default:
			raw, err := it.storedJSON()
			if err != nil {
				return nil, err
			}
			var c Item
			if err := json.Unmarshal(raw, &c); err != nil {
				return nil, err
			}
			s.Items[id] = &c
		}
	}
	return &s, nil
}

const viewSteps = 64

type viewStep struct {
	from, to  uint64
	integrity string
	changed   []string
}

func (v *LedgerView) record(s *State, touched []string, known bool) {
	prev := v.state
	if prev == nil || prev.HubID != s.HubID || s.Sequence < prev.Sequence || prev.Seal != SealVersion || s.Seal != SealVersion {
		v.steps = nil
		return
	}
	if prev.Sequence == s.Sequence && prev.Integrity == s.Integrity {
		return
	}
	if !known {
		if touched, known = manifestChanges(prev.Manifest, s.Manifest); !known {
			v.steps = nil
			return
		}
	}
	if n := len(v.steps); n > 0 && (v.steps[n-1].to != prev.Sequence || v.steps[n-1].integrity != prev.Integrity) {
		v.steps = nil
	}
	if len(v.steps) == viewSteps {
		v.steps = slices.Delete(v.steps, 0, 1)
	}
	v.steps = append(v.steps, viewStep{from: prev.Sequence, to: s.Sequence, integrity: s.Integrity, changed: slices.Clone(touched)})
}

func manifestChanges(was, now Manifest) ([]string, bool) {
	if was == nil || now == nil || reflect.ValueOf(was).UnsafePointer() == reflect.ValueOf(now).UnsafePointer() {
		return nil, false
	}
	var ids []string
	for id, e := range now {
		if before, ok := was[id]; !ok || before != e {
			ids = append(ids, id)
		}
	}
	for id := range was {
		if _, ok := now[id]; !ok {
			ids = append(ids, id)
		}
	}
	return ids, true
}

func (v *LedgerView) ChangedSince(s *State, after uint64) ([]string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	end := len(v.steps) - 1
	for end >= 0 && (v.steps[end].to != s.Sequence || v.steps[end].integrity != s.Integrity) {
		end--
	}
	if end < 0 {
		return nil, false
	}
	var ids []string
	for i := end; i >= 0; i-- {
		st := v.steps[i]
		if st.to < after || st.to == after && st.from < after {
			return ids, true
		}
		if st.from < after {
			return nil, false
		}
		ids = append(ids, st.changed...)
	}
	return ids, v.steps[0].from == after
}
