package factory

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

// Head is a ledger's head: the sequence and hash of its last event (zero
// and "" for a ledger that does not exist yet).
type Head struct {
	Seq  uint64
	Hash string
}

// HeadOf is the head of a chain of events.
func HeadOf(events []Event) Head {
	seq, hash := ledger.Head(events)
	return Head{seq, hash}
}

// ErrStaleHead refuses a commit that names a head the store no longer has:
// another writer committed first (SPEC 22.4 decision 2). Nothing was written.
var ErrStaleHead = errors.New("stale head: the ledger moved since it was loaded")

// commitAttempts bounds how often a transaction refused as stale is run
// again on the new head (AC3; 1.x's appendRetries).
const commitAttempts = 3

// LedgerStore is where a factory's ledger lives (SPEC 22.4 decisions 1 and
// 2): the chain of events and the sealed state at its head. Every write of
// the factory package goes through it. The file store keeps both in
// state.json; a hosted store keeps them in a database. A store never folds
// state from events: it keeps what the kernel computed.
type LedgerStore interface {
	// LoadHead returns the head and the sealed state at it, without its
	// events (State.Events is nil, State.Sequence is the head's sequence).
	LoadHead() (Head, *State, error)
	// ReadEvents returns the events after sequence after, oldest first, at
	// most limit of them (limit <= 0: all). after beyond the head is an error.
	ReadEvents(after uint64, limit int) ([]Event, error)
	// Commit appends events after expected and replaces the sealed state
	// with state (without events), only where the head is still expected:
	// otherwise it writes nothing and returns ErrStaleHead. A zero expected
	// head creates the ledger. Implementations check the commit with
	// CheckCommit.
	Commit(expected Head, events []Event, state *State) error
}

// fullLoader is a store that reads the whole State at once (the file
// store, which holds both in one file) or keeps a cached chain.
type fullLoader interface {
	loadFull() (*State, Head, error)
}

// exclusive is a store that serialises whole transactions (the file
// store's flock): the transaction runs on the store fn is given.
type exclusive interface {
	exclusive(fn func(LedgerStore) error) error
}

// Serialized is a store that holds a lock across a whole factory
// transaction, load to commit (a hosted store's advisory lock per factory,
// SPEC 22.4 decision 2), so that concurrent writers wait for one another
// instead of spending their retries. The head compare at commit stays the
// guarantee: a writer that skips the lock is still refused as stale.
type Serialized interface {
	Serialize(fn func() error) error
}

// SerializedContext is a Serialized store that waits for its lock only for
// a request that still waits for its answer: a command whose ctx has ended
// before it takes the lock is not run (it returns ctx's error), and one
// whose line is longer than ctx's deadline allows is refused at once with a
// *ShedError, so the hub never queues work its client will not wait for.
type SerializedContext interface {
	SerializeContext(ctx context.Context, fn func() error) error
}

// ErrShed is a command the hub refused without running it, because the
// line for the factory's lock is longer than its client waits: the client
// sends it again after RetryAfter with the same idempotency key.
var ErrShed = errors.New("the hub is busy: the line for the factory's lock is longer than the request's deadline")

// ShedError is ErrShed with the wait the hub expects before a retry finds a
// shorter line.
type ShedError struct {
	RetryAfter time.Duration
	Err        error // the request's end, when it ended while in line
}

func (e *ShedError) Error() string {
	msg := fmt.Sprintf("%v; retry after %s", ErrShed, e.RetryAfter.Round(time.Second))
	if e.Err != nil {
		msg += fmt.Sprintf(" (%v)", e.Err)
	}
	return msg
}

func (e *ShedError) Is(target error) bool { return target == ErrShed }

func (e *ShedError) Unwrap() error { return e.Err }

// gone is the request's end once nobody waits for its answer: its client
// went away, or its deadline (the client's own timeout) passed; nil while
// the client waits.
func (f *Factory) gone() error {
	if f.Context == nil {
		return nil
	}
	return f.Context.Err()
}

// CheckCommit checks that a commit is one a store may accept: events chain
// onto expected, and state carries no events, the sequence of the new head
// and the integrity digest bound to its hash. Every store calls it.
func CheckCommit(expected Head, events []Event, state *State) error {
	head, err := checkChain(expected, events, state, true)
	if err != nil {
		return err
	}
	if err := checkCommitSeal(state, head.Hash); err != nil {
		return fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	return nil
}

func CheckVouchedCommit(expected Head, events []Event, state *State) error {
	if state == nil || state.vouch == nil || state.Seal != SealVersion {
		return CheckCommit(expected, events, state)
	}
	head, err := checkChain(expected, events, state, false)
	if err != nil {
		return err
	}
	if err := checkVouched(state); err != nil {
		return fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	return nil
}

func checkChain(expected Head, events []Event, state *State, rehash bool) (Head, error) {
	if state == nil || len(state.Events) != 0 {
		return Head{}, errors.New("commit: the sealed state is stored without its events")
	}
	head := expected
	for _, e := range events {
		if e.Sequence != head.Seq+1 || e.Prev != head.Hash || rehash && e.Hash != ledger.HashOf(e) {
			return Head{}, fmt.Errorf("commit: event %d does not chain onto head %d", e.Sequence, head.Seq)
		}
		if !ledger.ValidKind(e.ActorKind) {
			return Head{}, fmt.Errorf("commit: event %d: actor kind %q is not person, agent or satelle", e.Sequence, e.ActorKind)
		}
		head = Head{e.Sequence, e.Hash}
	}
	if head.Seq == 0 {
		return Head{}, errors.New("commit: a ledger starts with an event")
	}
	if state.Sequence != head.Seq {
		return Head{}, fmt.Errorf("commit: state at sequence %d, head at %d", state.Sequence, head.Seq)
	}
	return head, nil
}

// checkCommitSeal checks a committed state's seal at head: under seal 2,
// its manifest is exactly its items' and the seal is over its header and
// that manifest; under seal 1, the digest of the whole state.
func checkCommitSeal(state *State, head string) error {
	switch {
	case state.Integrity == "":
		return errors.New("no integrity digest")
	case state.Seal == SealVersion:
		return checkSeal2(state, head, true)
	case state.Seal != 0:
		return fmt.Errorf("unknown seal %d", state.Seal)
	case state.Manifest != nil:
		return errors.New("a seal 1 state carries a manifest")
	case state.Integrity != integrityAt(state, head):
		return errors.New("the integrity digest does not match")
	}
	return nil
}

// VerifyOnto checks that events continue the chain at head: each names the
// head before it, carries its content's hash and a valid actor kind. A
// hosted store checks its chain from the last sequence it verified with it.
func VerifyOnto(head Head, events []Event) error { return verifyOnto(head, events) }

// CheckSealed checks that a stored state is bound to head: it carries no
// events, the head's sequence and a seal bound to the head's hash, checked
// as a commit checks it: under seal 2 its stored manifest against its items
// and the seal over its header and that manifest (SPEC 22.4 decision 4).
func CheckSealed(head Head, s *State) error {
	switch {
	case s == nil || len(s.Events) != 0:
		return errors.New("the sealed state is stored with its events")
	case s.Sequence != head.Seq:
		return fmt.Errorf("the state at sequence %d is not bound to head %d", s.Sequence, head.Seq)
	}
	if err := checkCommitSeal(s, head.Hash); err != nil {
		return fmt.Errorf("the state's seal does not match its content bound to head %d: %w", head.Seq, err)
	}
	return nil
}

// verifyOnto checks that events continue the chain at head.
func verifyOnto(head Head, events []Event) error {
	for _, e := range events {
		if e.Sequence != head.Seq+1 || e.Prev != head.Hash || e.Hash != ledger.HashOf(e) || !ledger.ValidKind(e.ActorKind) {
			return fmt.Errorf("ledger: event %d does not continue the chain at %d", e.Sequence, head.Seq)
		}
		head = Head{e.Sequence, e.Hash}
	}
	return nil
}

// Load reads the full State at the store's head, its events the whole chain
// to it, and verifies it: the chain, the state's seal and its binding to the
// head. A factory transaction always runs on such a State (AC2).
func Load(store LedgerStore) (*State, error) {
	s, _, err := loadFull(store)
	return s, err
}

func loadFull(store LedgerStore) (*State, Head, error) {
	if l, ok := store.(fullLoader); ok {
		return l.loadFull()
	}
	head, s, err := store.LoadHead()
	if err != nil {
		return nil, Head{}, err
	}
	events, err := readTo(store, 0, head)
	if err != nil {
		return nil, Head{}, err
	}
	s.Events = events
	if err := verifyLoaded(s, head); err != nil {
		return nil, Head{}, err
	}
	return s, head, nil
}

// readTo reads the events after sequence after up to head, never past it:
// another writer may commit between reading the head and its events.
func readTo(store LedgerStore, after uint64, head Head) ([]Event, error) {
	if head.Seq <= after {
		return nil, nil
	}
	return store.ReadEvents(after, int(head.Seq-after))
}

// verifyLoaded checks a State assembled from a store: its events end at the
// store's head, its sequence is the head's, its seal holds and it is valid.
func verifyLoaded(s *State, head Head) error {
	if err := verifyState(s, head); err != nil {
		return err
	}
	if err := ledger.Verify(s.Events); err != nil {
		return fmt.Errorf("state.json: %w", err)
	}
	return nil
}

func verifyState(s *State, head Head) error {
	if HeadOf(s.Events) != head || s.Sequence != head.Seq {
		return fmt.Errorf("ledger: the state at sequence %d is not bound to head %d", s.Sequence, head.Seq)
	}
	if !s.upgraded {
		if err := checkIntegrity(s); err != nil {
			return err
		}
	}
	return validateFold(s, s.Items)
}

func Sealed(s *State) *State { return sealedState(s) }

// sealedState is s as a store keeps it beside the events: without them,
// sealed with its integrity digest under s.Seal (with its manifest under
// seal 2). It shares s's maps.
func sealedState(s *State) *State {
	c := *s
	c.Events = nil
	sealInPlace(&c, HeadOf(s.Events).Hash)
	return &c
}

// sealInPlace sets s's manifest (seal 2; none under seal 1) and integrity
// digest at head.
func sealInPlace(s *State, head string) {
	s.Manifest, s.Integrity = nil, ""
	if s.Seal == SealVersion {
		s.Manifest = ManifestOf(s.Items)
		s.Integrity = seal2(head, headerJSON(s), s.Manifest)
		return
	}
	s.Integrity = integrityAt(s, head)
}

func sealedBytes(s *State) []byte {
	c := *s
	c.Events = nil
	b, err := json.Marshal(&c)
	if err != nil {
		panic(err) // JSON data types only
	}
	return b
}

// transact runs fn as one factory transaction on store: load the full
// State at the head, run the command, commit its events with the new sealed
// state after that head. A commit refused as stale runs the command again
// on the new head, at most commitAttempts times, so its checks always run on
// the state it commits on (AC3). fn may therefore run more than once: it
// resets whatever it reports to its caller (a wrote flag, an ID, a list) at
// its start and never changes what it captured, so nothing an aborted
// attempt did reaches the caller or the commit.
func (f *Factory) transact(store LedgerStore, fn func(*State) error) error {
	for range commitAttempts {
		result, err := f.attempt(store, fn)
		if errors.Is(err, ErrStaleHead) {
			continue
		}
		if err != nil {
			return err
		}
		return result
	}
	return fmt.Errorf("the factory kept moving: the command was refused as stale %d times; run it again", commitAttempts)
}

// attempt returns the command's own result (nil or a refusal that still
// commits) and an error when nothing was committed.
func (f *Factory) attempt(store LedgerStore, fn func(*State) error) (error, error) {
	s, head, done, err := transactionState(store)
	if err != nil {
		return nil, err
	}
	keep := true
	defer func() { done(s, keep) }()
	if r, ok := HostedRetired(s); ok {
		return nil, fmt.Errorf("%w: it went back to host %s", ErrHostedRetired, r.Host)
	}
	if r := f.Request; r != nil && r.Key != "" && r.Committed == (Head{}) {
		prior, ok, err := f.committedCommandOn(store, s, *r)
		if err != nil {
			return nil, err
		}
		if ok {
			*r = prior
			r.Hub, r.Replayed = s.HubID, true
			return nil, ErrReplayed
		}
	}
	if f.DriverEpoch != 0 {
		if err := s.DriverFence(f.DriverEpoch); err != nil {
			return nil, err
		}
	}
	expiries := ExpiriesOf(store)
	var rows Expiries
	if fresh, ok := expiries.(FreshExpiries); ok {
		// Under the writer lock: the rows as they are, not a cached copy
		// another machine's renewal may have outdated.
		if rows, err = fresh.LoadExpiriesNow(); err != nil {
			return nil, err
		}
	} else if expiries != nil {
		if rows, err = expiries.LoadExpiries(); err != nil {
			return nil, err
		}
	}
	if f.Guard != nil {
		restore := s.overlay(rows)
		err := f.Guard(s)
		restore()
		s.expiries = nil
		if err != nil {
			return nil, err
		}
	}
	keep = false
	incremental := s.Seal == SealVersion && s.Manifest != nil && !s.upgraded
	var before []byte
	var whole, core []byte
	if incremental {
		before, core = headerAt(s, 0), coreHeader(s)
		if auditTouched {
			whole = sealedBytes(s)
		}
	} else {
		before = sealedBytes(s)
	}
	s.origin, s.clock, s.entropy, s.marked = f.Origin, f.EventClock, f.Entropy, nil
	f.attach(s)
	if s.upgraded {
		if s.HubID == "" {
			if s.HubID, err = ledger.NewHubID(); err != nil {
				return nil, err
			}
		}
		s.record("satelle", "ledger.upgrade", s.HubID, "", mustJSON(map[string]any{
			"from": LegacySchema, "to": Schema, "hub": s.HubID}))
	}
	sealWith(s, cmp.Or(f.sealAt, SealVersion))
	var renewing []Expiry
	restore := s.overlay(rows)
	if expiries != nil {
		s.renewing = &renewing
	}
	result := fn(s)
	restore()
	s.expiries, s.renewing = nil, nil
	var stop refusal
	if result != nil && !errors.As(result, &stop) {
		keep = incremental && s.unchangedSince(head, before, core)
		if keep && whole != nil && (!bytes.Equal(sealedBytes(s), whole) || ledger.Verify(s.Events) != nil) {
			keep = false
			if d, ok := store.(interface{ Drop() }); ok {
				d.Drop()
			}
			return nil, fmt.Errorf("audit: the command was refused (%w) after changing the state or its chain without naming or marking what it changed", result)
		}
		// A refused command may have changed an item it never named or
		// marked before it refused: the held state is kept only while every
		// held item still matches its manifest entry. Otherwise it is
		// restored as after a dropped transaction (every held item digested
		// again) or loaded whole, so no refused command's change survives.
		// A no-op (errUnchanged) is checked on the store's audit sample
		// only; a mismatch there refuses it and the next command reloads.
		switch {
		case !keep:
		case errors.Is(result, errUnchanged):
			if auditsNoop(store) {
				if err := checkSeal2(s, head.Hash, true); err != nil {
					keep = false
					noopMismatch(store)
					return nil, fmt.Errorf("audit: a command that changed nothing (%v) left the state changed without naming or marking it: %w", result.Error(), err)
				}
			}
		case checkSeal2(s, head.Hash, true) != nil:
			keep = false
		}
		return nil, result
	}
	if s.obs != nil {
		anchorObservations(s, s.obs)
	}
	events := s.Events[head.Seq:]
	var next *State
	if incremental && s.Seal == SealVersion && s.Manifest != nil {
		next, err = sealedChange(s, events, before, core)
	} else {
		next, err = sealedWhole(s, events, before)
	}
	if err != nil {
		return nil, err
	}
	if whole != nil {
		if err := auditChange(s, next, whole); err != nil {
			return nil, err
		}
	}
	// The client that sent the command went away while it ran: nothing is
	// committed for it, and its retry runs it again under the same key.
	if err := f.gone(); err != nil {
		return nil, err
	}
	if next == nil {
		if len(renewing) > 0 {
			if err := expiries.PutExpiries(head, renewing); err != nil {
				return nil, err
			}
		}
		keep = true
		return result, nil
	}
	if r := f.Request; r != nil && r.Key != "" {
		done := CommandRequest{Hub: s.HubID, Actor: r.Actor, Key: r.Key, Committed: HeadOf(events), At: time.Now()}
		if result != nil {
			done.Refusal = result.Error()
		}
		if err := f.commitCommand(store, s.HubID, done, r.Committed == (Head{}), head, events, next); err != nil {
			return nil, err
		}
		*r = done
	} else if err := store.Commit(head, events, next); err != nil {
		return nil, err
	}
	s.Manifest, s.Integrity, s.Seal, s.upgraded, s.marked = next.Manifest, next.Integrity, next.Seal, false, nil
	keep = true
	notifyCommit(store)
	if len(renewing) > 0 {
		if err := expiries.PutExpiries(HeadOf(s.Events), renewing); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func sealedWhole(s *State, events []Event, before []byte) (*State, error) {
	if err := validateFold(s, s.Items); err != nil {
		return nil, err
	}
	next := sealedState(s)
	if len(events) == 0 && bytes.Equal(sealedBytes(next), before) {
		return nil, nil
	}
	return next, nil
}

func sealedChange(s *State, events []Event, before, core []byte) (*State, error) {
	if !bytes.Equal(coreHeader(s), core) {
		return sealedWhole(s, events, nil)
	}
	header := headerJSON(s)
	items, touched, differ := s.retouch(events)
	if len(s.Manifest) != len(s.Items) {
		return sealedWhole(s, events, nil)
	}
	if err := validateFold(s, items); err != nil {
		return nil, err
	}
	if len(events) == 0 && !differ && bytes.Equal(headerAt(s, 0), before) {
		return nil, nil
	}
	next := *s
	next.Events = nil
	next.Integrity, s.manifestIDs = sealSorted(HeadOf(s.Events).Hash, header, s.Manifest, s.manifestIDs)
	next.manifestIDs = s.manifestIDs
	next.vouch = &vouch{touched: touched, integrity: next.Integrity, header: header}
	return &next, nil
}

var auditTouched bool

func auditChange(s, next *State, before []byte) error {
	if next == nil {
		if !bytes.Equal(sealedBytes(s), before) {
			return errors.New("audit: a transaction found no change in a state it changed")
		}
		return nil
	}
	full := ManifestOf(s.Items)
	for id, d := range full {
		if next.Manifest[id] != d {
			return fmt.Errorf("audit: item %s changed but no event of the transaction names it", id)
		}
	}
	if len(full) != len(next.Manifest) || next.Integrity != seal2(HeadOf(s.Events).Hash, headerJSON(s), full) {
		return errors.New("audit: the incremental seal differs from the whole one")
	}
	return nil
}

type holder interface {
	hold() (*State, Head, func(*State, bool), error)
}

func transactionState(store LedgerStore) (*State, Head, func(*State, bool), error) {
	if h, ok := store.(holder); ok {
		return h.hold()
	}
	s, head, err := loadFull(store)
	return s, head, func(*State, bool) {}, err
}

func (f *Factory) ledger() LedgerStore {
	if f.Store != nil {
		return f.Store
	}
	if hasSQLite(f.Dir) {
		return openShared(f.Dir)
	}
	if useSQLite(f.Dir) {
		noticeFileStore(f.Dir)
	}
	return &FileStore{Dir: f.Dir}
}

func (f *Factory) LedgerStore() LedgerStore { return f.ledger() }

type headProber interface {
	probeHead() (Head, error)
}

type HeadProber interface {
	ProbeHead() (Head, error)
}

func (f *Factory) Head() (Head, error) { return probeHead(f.ledger()) }

type HeadMovesWithState interface {
	HeadMovesWithState() bool
}

func headMovesWithState(store LedgerStore) bool {
	m, ok := store.(HeadMovesWithState)
	return ok && m.HeadMovesWithState()
}

func probeHead(store LedgerStore) (Head, error) {
	if p, ok := store.(headProber); ok {
		return p.probeHead()
	}
	if p, ok := store.(HeadProber); ok {
		return p.ProbeHead()
	}
	head, _, err := store.LoadHead()
	return head, err
}

func openShared(dir string) LedgerStore {
	s, err := sharedSQLite(dir)
	if err != nil {
		return failedStore{err}
	}
	return s
}

func moved(dir string) bool {
	return hasSQLite(dir)
}

// read runs fn on the verified State at the head, under the file store's
// lock when the factory keeps its ledger in a file.
func (f *Factory) read(fn func(*State) error) error {
	run := func(store LedgerStore) error {
		s, _, err := loadFull(store)
		if err != nil {
			return err
		}
		if s, err = withExpiries(store, s); err != nil {
			return err
		}
		f.attach(s)
		if f.Guard != nil {
			if err := f.Guard(s); err != nil {
				return err
			}
		}
		return fn(s)
	}
	if fs, ok := f.ledger().(*FileStore); ok {
		return lockDir(fs.Dir, false, func() error {
			if moved(fs.Dir) {
				return run(openShared(fs.Dir))
			}
			return run(&heldFile{fs: fs})
		})
	}
	return run(f.ledger())
}

type NewerSchemaError struct {
	Ledger, Build int
	File          string
}

func (e *NewerSchemaError) Error() string {
	return fmt.Sprintf("%s: the ledger is at schema %d, newer than schema %d, the highest this build supports: a newer satelle wrote it, "+
		"so this build reads and writes nothing and records no gate result; the driver reloads onto the new build between sweeps "+
		"(restart satelle serve if its [driver] reload is off), and commands run from the new build work now", cmp.Or(e.File, "state.json"), e.Ledger, e.Build)
}

type NewerLedgerError struct{ Err error }

func (e *NewerLedgerError) Error() string { return e.Err.Error() }

func (e *NewerLedgerError) Unwrap() error { return e.Err }

func IsNewerLedger(err error) bool {
	return errors.As(err, new(*NewerSchemaError)) || errors.As(err, new(*NewerLedgerError))
}

func newerField(err error) error {
	if err != nil && strings.HasPrefix(err.Error(), "json: unknown field ") {
		return &NewerLedgerError{Err: err}
	}
	return err
}

// FileStore keeps the ledger in Dir/state.json, the chain and the sealed
// state at its head in one file, replaced by atomic rename under the flock
// on Dir/lock.
type FileStore struct{ Dir string }

// NewFileStore is the file store at dir.
func NewFileStore(dir string) *FileStore { return &FileStore{Dir: dir} }

func (fs *FileStore) path() string { return filepath.Join(fs.Dir, "state.json") }

// read returns the whole file; a schema 2 ledger is upgraded in memory
// (sealed into a chain), which the next commit writes.
func (fs *FileStore) read() (*State, error) {
	s, err := ReadStateFile(fs.Dir)
	if err != nil {
		return nil, err
	}
	if s.Schema == LegacySchema {
		upgradeLegacy(s)
		s.upgraded = true
	}
	return s, nil
}

func (fs *FileStore) LoadHead() (Head, *State, error) {
	s, err := fs.read()
	if err != nil {
		return Head{}, nil, err
	}
	head := HeadOf(s.Events)
	s.Events = nil
	return head, s, nil
}

func (fs *FileStore) probeHead() (Head, error) {
	s, err := View(&Factory{Store: fs}).Current()
	if err != nil {
		return Head{}, err
	}
	return HeadOf(s.Events), nil
}

func (fs *FileStore) ReadEvents(after uint64, limit int) ([]Event, error) {
	s, err := fs.read()
	if err != nil {
		return nil, err
	}
	return eventsAfter(s.Events, after, limit)
}

func eventsAfter(events []Event, after uint64, limit int) ([]Event, error) {
	if after > uint64(len(events)) {
		return nil, fmt.Errorf("ledger: no events after %d: the head is at %d", after, len(events))
	}
	out := events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return slices.Clone(out), nil
}

func (fs *FileStore) loadFull() (*State, Head, error) {
	s, err := fs.read()
	if err != nil {
		return nil, Head{}, err
	}
	head := HeadOf(s.Events)
	if err := verifyLoaded(s, head); err != nil {
		return nil, Head{}, err
	}
	return s, head, nil
}

// Commit takes the lock, so that of two committers after one head exactly
// one wins. A zero expected head creates the ledger, refused when it exists.
func (fs *FileStore) Commit(expected Head, events []Event, state *State) error {
	if err := refuseJoined(fs.Dir); err != nil {
		return err
	}
	if err := CheckCommit(expected, events, state); err != nil {
		return err
	}
	create := expected == Head{}
	if create {
		if err := os.MkdirAll(fs.Dir, 0700); err != nil {
			return err
		}
	}
	return lockDir(fs.Dir, create, func() error {
		return (&heldFile{fs: fs}).Commit(expected, events, state)
	})
}

// exclusive holds the lock for a whole transaction, as the file store has
// always done, and refuses a retired writer or a joined replica first.
func (fs *FileStore) exclusive(fn func(LedgerStore) error) error {
	return lockDir(fs.Dir, false, func() error {
		if err := writable(fs.Dir); err != nil {
			return err
		}
		if moved(fs.Dir) {
			return fn(openShared(fs.Dir))
		}
		return fn(&heldFile{fs: fs})
	})
}

// heldFile is the file store under a lock its caller holds: it keeps the
// file it loaded, which nothing else can replace until the lock is released.
type heldFile struct {
	fs     *FileStore
	loaded *State
}

func (h *heldFile) LoadHead() (Head, *State, error) { return h.fs.LoadHead() }

func (h *heldFile) probeHead() (Head, error) { return h.fs.probeHead() }
func (h *heldFile) ReadEvents(after uint64, limit int) ([]Event, error) {
	return h.fs.ReadEvents(after, limit)
}

func (h *heldFile) loadFull() (*State, Head, error) {
	s, head, err := h.fs.loadFull()
	if err != nil {
		return nil, Head{}, err
	}
	// Keep the chain as read: the transaction appends to its own slice.
	h.loaded = &State{Events: slices.Clip(s.Events)}
	s.Events = slices.Clip(s.Events)
	return s, head, nil
}

func (h *heldFile) Commit(expected Head, events []Event, state *State) error {
	if err := CheckCommit(expected, events, state); err != nil {
		return err
	}
	var chain []Event
	switch {
	case h.loaded != nil:
		chain = h.loaded.Events
	case expected == Head{}:
		if _, err := os.Lstat(h.fs.path()); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("factory %s already exists: %w", h.fs.Dir, ErrStaleHead)
		}
	default:
		current, err := h.fs.read()
		if err != nil {
			return err
		}
		chain = current.Events
	}
	if HeadOf(chain) != expected {
		return ErrStaleHead
	}
	full := *state
	full.Events = append(slices.Clip(chain), events...)
	b, err := json.Marshal(&full)
	if err != nil {
		return err
	}
	info, err := installed(h.fs.path(), b, false)
	if err != nil {
		return err
	}
	h.loaded = &State{Events: slices.Clip(full.Events)}
	wrote(newFileKey(h.fs.Dir), expected, events, state, info)
	notifyCommit(h)
	return nil
}

// CachedLedger keeps the chain of a store it reads in memory, as a hosted
// server keeps each factory it serves (SPEC 22.4 decision 2). Before each
// transaction it reads the head and only the events after its cached head,
// verifying them onto its chain, so a transaction still runs on the whole
// chain (AC2). A commit it makes extends the cache.
type CachedLedger struct {
	Store LedgerStore

	mu     sync.Mutex
	events []Event // the verified chain to head
	head   Head
	warm   bool
	held   *State
	lent   bool
	gen    uint64
	wrote  string

	restores atomic.Uint64
	catchUps atomic.Uint64
}

// NewCachedLedger caches the chain of store.
func NewCachedLedger(store LedgerStore) *CachedLedger { return &CachedLedger{Store: store} }

func (c *CachedLedger) LoadHead() (Head, *State, error) { return c.Store.LoadHead() }

func (c *CachedLedger) probeHead() (Head, error) { return probeHead(c.Store) }

func (c *CachedLedger) HeadMovesWithState() bool { return headMovesWithState(c.Store) }

func (c *CachedLedger) ReadEvents(after uint64, limit int) ([]Event, error) {
	return c.Store.ReadEvents(after, limit)
}

// Drop forgets the cached chain; the next load reads it whole.
func (c *CachedLedger) Drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop()
}

func (c *CachedLedger) drop() {
	c.events, c.head, c.warm, c.held, c.wrote = nil, Head{}, false, nil, ""
	c.gen++
}

func (c *CachedLedger) loadFull() (*State, Head, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load()
}

func (c *CachedLedger) load() (*State, Head, error) {
	head, s, err := c.Store.LoadHead()
	if err != nil || !c.warm || head != c.head || !headMovesWithState(c.Store) {
		c.gen, c.wrote = c.gen+1, ""
	}
	if err != nil {
		return nil, Head{}, err
	}
	if !c.warm || c.head.Seq > head.Seq {
		chain, err := readTo(c.Store, 0, head)
		if err != nil {
			return nil, Head{}, err
		}
		s.Events = slices.Clip(chain)
		if err := verifyLoaded(s, head); err != nil {
			c.drop()
			return nil, Head{}, err
		}
		c.events, c.head, c.warm, c.held = chain, head, true, nil
		return s, head, nil
	}
	newer, err := readTo(c.Store, c.head.Seq, head)
	if err != nil {
		return nil, Head{}, err
	}
	if err := verifyOnto(c.head, newer); err != nil {
		return nil, Head{}, err
	}
	c.extend(newer)
	s.Events = slices.Clip(c.events)
	if err := verifyState(s, head); err != nil {
		c.drop()
		return nil, Head{}, err
	}
	return s, head, nil
}

func (c *CachedLedger) extend(events []Event) {
	if len(events) == 0 {
		return
	}
	n := len(c.events)
	switch {
	case cap(c.events) >= n+len(events) && &c.events[:n+1][n] == &events[0]:
		c.events = c.events[:n+len(events)]
	case c.lent:
		c.events = append(slices.Clip(c.events), events...)
	default:
		c.events = append(c.events, events...)
	}
	c.head, c.held = HeadOf(c.events), nil
}

func (c *CachedLedger) hold() (*State, Head, func(*State, bool), error) {
	s, head, gen, stale, err := c.holdAtHead()
	if err != nil {
		return nil, Head{}, nil, err
	} else if s != nil {
		return s, head, c.returnedAt(gen, s.Integrity), nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = nil
	if stale.state != nil && !c.lent && c.gen == gen && c.warm && c.head == stale.at {
		if s, head := c.catchUp(stale.state); s != nil {
			s.Events = c.lend()
			return s, head, c.returnedAt(c.gen, s.Integrity), nil
		}
	}
	s, head, err = c.load()
	if err != nil {
		return nil, Head{}, nil, err
	}
	if c.lent {
		return s, head, func(*State, bool) {}, nil
	}
	s.Events = c.lend()
	return s, head, c.returnedAt(c.gen, s.Integrity), nil
}

// staleHeld is the held state a probe found behind the store's head (another
// process committed), and the head it was held at.
type staleHeld struct {
	state *State
	at    Head
}

func (c *CachedLedger) holdAtHead() (s *State, head Head, gen uint64, stale staleHeld, err error) {
	c.mu.Lock()
	held, at := c.held, c.head
	gen = c.gen
	if held == nil || c.lent {
		c.mu.Unlock()
		return nil, Head{}, gen, staleHeld{}, nil
	}
	c.held, c.lent = nil, true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lent = false
		if s == nil || c.gen != gen || !c.warm || c.head != at {
			s = nil
			return
		}
		s.Events = c.lend()
	}()
	if head, err = probeHead(c.Store); err == nil && head == at {
		s = held
	} else if err == nil && head.Seq > at.Seq {
		stale = staleHeld{state: held, at: at}
	}
	return s, head, gen, stale, err
}

// catchUp moves the cache from the held state at its head to the store's
// head (another process committed) by reading only the events after its
// head and the item rows changed since (ChangeReader): a command arriving
// at a process that is behind catches up, then runs (sto_c1a132a7). nil
// when the store cannot name the changes: the caller loads whole. Called
// with c.mu held.
func (c *CachedLedger) catchUp(held *State) (*State, Head) {
	cr, ok := c.Store.(ChangeReader)
	if !ok {
		return nil, Head{}
	}
	from := c.head
	head, header, touched, rows, err := cr.LoadChanges(from)
	if err != nil || head.Seq <= from.Seq {
		return nil, Head{}
	}
	newer, err := readTo(c.Store, from.Seq, head)
	if err != nil || verifyOnto(from, newer) != nil {
		return nil, Head{}
	}
	c.extend(newer)
	c.gen, c.wrote = c.gen+1, ""
	s := caughtUp(held, head, header, touched, rows, slices.Clip(c.events))
	if s == nil {
		return nil, Head{}
	}
	c.catchUps.Add(1)
	return s, head
}

// CatchUps counts the commands that caught the cache up from the rows
// changed since its head instead of loading the state whole.
func (c *CachedLedger) CatchUps() uint64 { return c.catchUps.Load() }

// LoadChanges reads the changes of the store it caches (ChangeReader).
func (c *CachedLedger) LoadChanges(after Head) (Head, []byte, []string, []ItemRow, error) {
	if cr, ok := c.Store.(ChangeReader); ok {
		return cr.LoadChanges(after)
	}
	return Head{}, nil, nil, nil, ErrNoChanges
}

const chainSlack = 256

func (c *CachedLedger) lend() []Event {
	c.lent = true
	if cap(c.events)-len(c.events) < chainSlack {
		c.events = slices.Grow(c.events, chainSlack)
	}
	return c.events
}

func (c *CachedLedger) returnedAt(gen uint64, integrity string) func(*State, bool) {
	return func(s *State, keep bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lent = false
		unchanged := c.gen == gen || c.gen == gen+1 && c.wrote != "" && c.wrote == s.Integrity
		switch {
		case keep && unchanged && c.warm && s.Sequence == c.head.Seq && HeadOf(s.Events) == c.head:
			s.origin, s.clock, s.entropy, s.obs, s.reduced, s.marked = Origin{}, nil, nil, nil, nil, nil
			c.held = s
		case !keep && c.gen == gen && c.warm:
			// Dropped after changing the state, nothing committed: read
			// back only what it named, not every item.
			if r := restoreHeld(c.Store, s, c.head, integrity, c.events); r != nil {
				c.held = r
				c.restores.Add(1)
			}
		}
	}
}

// Restores counts the held states rebuilt from the rows a dropped
// transaction named, instead of a whole load.
func (c *CachedLedger) Restores() uint64 { return c.restores.Load() }

// Serialize runs fn under the lock of the store it caches, if it has one.
func (c *CachedLedger) Serialize(fn func() error) error {
	if x, ok := c.Store.(Serialized); ok {
		return x.Serialize(fn)
	}
	return fn()
}

// SerializeContext runs fn under the lock of the store it caches, waiting
// for it only while ctx lives when the store can (SerializedContext).
func (c *CachedLedger) SerializeContext(ctx context.Context, fn func() error) error {
	if x, ok := c.Store.(SerializedContext); ok {
		return x.SerializeContext(ctx, fn)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Serialize(fn)
}

func (c *CachedLedger) Commit(expected Head, events []Event, state *State) error {
	err := c.Store.Commit(expected, events, state)
	c.committed(expected, events, state, err)
	if err == nil {
		heldWrote(c, expected, events, state)
	}
	return err
}

func (c *CachedLedger) committed(expected Head, events []Event, state *State, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held, c.wrote = nil, ""
	c.gen++
	switch {
	case err == nil && c.warm && c.head == expected:
		c.extend(events)
		if state != nil {
			c.wrote = state.Integrity
		}
	case err == nil, errors.Is(err, ErrStaleHead), errors.As(err, new(*ItemMismatch)):
	default:
		c.drop()
	}
}
