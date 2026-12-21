package factory

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

// rowStore is a flatStore that also reads the rows of named items
// (ItemRowReader), counting them; corrupt alters the rows it returns.
type rowStore struct {
	*flatStore
	rowReads int
	corrupt  func(*ItemRow)
	refuse   error // a commit's audit refusal

	sampleNoop     bool // the no-op audit's answer (NoopAuditor)
	noopAudits     int  // no-ops that asked it
	noopMismatches int
}

func (m *rowStore) AuditNoop() bool { m.noopAudits++; return m.sampleNoop }
func (m *rowStore) NoopMismatch()   { m.noopMismatches++ }

func (m *rowStore) Commit(expected Head, events []Event, state *State) error {
	if m.refuse != nil {
		return m.refuse
	}
	return m.flatStore.Commit(expected, events, state)
}

func (m *rowStore) LoadItemRows(ids []string) (Head, []byte, []ItemRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []ItemRow
	for _, id := range ids {
		b, ok := m.items[id]
		if !ok {
			continue
		}
		r := ItemRow{ID: id, Body: b, Item: m.digests[id].Item, Stub: m.digests[id].Stub}
		if m.corrupt != nil {
			m.corrupt(&r)
		}
		rows = append(rows, r)
		m.rowReads++
	}
	return HeadOf(m.events), m.header, rows, nil
}

func rowLedger(t *testing.T) (*Factory, *rowStore, []string) {
	t.Helper()
	_, flat, ids := flatLedgerIn(t, 2_000)
	flat.movingHead = true // as the hosted store: a new state comes with a new head
	store := &rowStore{flatStore: flat}
	f := &Factory{Store: NewCachedLedger(store)}
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	return f, store, ids
}

var errDropped = errors.New("dropped after a change")

// dropAfter changes the named items (an event on each) and the unnamed
// ones (no event, no mark), then fails: nothing is committed.
func dropAfter(f *Factory, named, unnamed []string) error {
	return f.update(func(s *State) error {
		for _, id := range named {
			s.Items[id].Fields["title"] = "dirty"
			s.record("bob", "story.note", id, "", "{}")
		}
		for _, id := range unnamed {
			s.Items[id].Fields["title"] = "unnamed"
		}
		return errDropped
	})
}

// A transaction that changed the held state and committed nothing (refused
// after a change, or its client gone) does not cost the next command a
// load of every item: the held state reads back only the rows it named,
// and carries the head's seal again.
func TestADroppedTransactionRestoresTheHeldStateFromTheRowsItNamed(t *testing.T) {
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	loads := store.loads
	if err := dropAfter(f, ids[1:3], nil); !errors.Is(err, errDropped) {
		t.Fatalf("the transaction returned %v", err)
	}
	if c.Restores() != 1 || store.rowReads != 2 {
		t.Fatalf("the dropped transaction restored the held state %d times reading %d rows, want once reading 2", c.Restores(), store.rowReads)
	}
	if err := renewItem(f, ids[3], 1); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads {
		t.Fatalf("the command after a dropped transaction loaded the whole state %d times", store.loads-loads)
	}
	stored := storedState(t, store.flatStore)
	for _, id := range ids[1:3] {
		if strings.Contains(stored.Items[id].Fields["title"], "dirty") {
			t.Fatalf("the dropped change to %s was committed", id)
		}
	}
	if held, want := sealedBytes(c.held), sealedBytes(Sealed(stored)); string(held) != string(want) {
		t.Fatal("the restored held state is not the state the store holds")
	}
}

// A row that does not match its digests, or a change the transaction did
// not name (found by the audit, every time in tests), is never restored:
// the next command loads the state whole.
func TestAHeldStateIsNotRestoredFromABadRowOrPastAnUnnamedChange(t *testing.T) {
	for _, tc := range []struct {
		name    string
		corrupt func(*ItemRow)
		unnamed bool
	}{
		{name: "a row altered under its digest", corrupt: func(r *ItemRow) { r.Body = []byte(strings.Replace(string(r.Body), "story ", "altered ", 1)) }},
		{name: "a change the transaction did not name", unnamed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, store, ids := rowLedger(t)
			c := f.Store.(*CachedLedger)
			store.corrupt = tc.corrupt
			var unnamed []string
			if tc.unnamed {
				unnamed = ids[4:5]
			}
			if err := dropAfter(f, ids[1:2], unnamed); !errors.Is(err, errDropped) {
				t.Fatalf("the transaction returned %v", err)
			}
			store.corrupt = nil
			if c.Restores() != 0 || c.held != nil {
				t.Fatal("the held state was restored")
			}
			loads := store.loads
			if err := renewItem(f, ids[3], 1); err != nil {
				t.Fatal(err)
			}
			if store.loads != loads+1 {
				t.Fatalf("the next command loaded the whole state %d times, want once", store.loads-loads)
			}
			stored := storedState(t, store.flatStore)
			if stored.Items[ids[1]].Fields["title"] == "dirty" || stored.Items[ids[4]].Fields["title"] == "unnamed" {
				t.Fatal("a dropped change was committed")
			}
		})
	}
}

// Viewed reads the head this process's view holds: after a commit this
// process made, no load of the state.
func TestViewedReadsTheHeadTheViewHoldsWithoutALoad(t *testing.T) {
	f, store, ids := rowLedger(t)
	if _, err := f.Viewed(); err != nil {
		t.Fatal(err)
	}
	if err := renewItem(f, ids[2], 7); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	s, err := f.Viewed()
	if err != nil {
		t.Fatal(err)
	}
	if store.loads != loads {
		t.Fatalf("Viewed loaded the whole state %d times after a commit this process made", store.loads-loads)
	}
	if s.Items[ids[2]].Fields["renewed"] != "7" || s.Sequence != storedState(t, store.flatStore).Sequence {
		t.Fatal("Viewed is not the state at the head")
	}
}

// Fable's D1: a command that changes an item and fails before it records an
// event on it (here, after recording one on another item) leaves no change
// in memory, with the test binary's audit off as in production: the restore
// digests every held item again and loads the state whole on a mismatch, so
// no later commit naming the item writes the change.
func TestAChangeToAnItemACommandNeverNamedDoesNotSurviveItsFailure(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	title := storedState(t, store.flatStore).Items[ids[4]].Fields["title"]
	if err := dropAfter(f, ids[1:2], ids[4:5]); !errors.Is(err, errDropped) {
		t.Fatalf("the transaction returned %v", err)
	}
	if c.Restores() != 0 || c.held != nil {
		t.Fatal("the held state was restored with a change to an item the command never named")
	}
	if err := renewItem(f, ids[4], 9); err != nil {
		t.Fatal(err)
	}
	stored := storedState(t, store.flatStore)
	if got := stored.Items[ids[4]].Fields["title"]; got != title {
		t.Fatalf("the next commit naming %s wrote the failed command's change: title %q, want %q", ids[4], got, title)
	}
	if held, want := sealedBytes(c.held), sealedBytes(Sealed(stored)); string(held) != string(want) {
		t.Fatal("the held state is not the state the store holds")
	}
}

// A commit the store's audit refuses leaves no held state: the next command
// loads the state whole.
func TestACommitTheAuditRefusesLeavesNoHeldState(t *testing.T) {
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	store.refuse = &ItemMismatch{Item: ids[1]}
	if err := renewItem(f, ids[1], 3); err == nil {
		t.Fatal("the refused commit succeeded")
	}
	store.refuse = nil
	if c.held != nil || c.Restores() != 0 {
		t.Fatal("a commit the audit refused left a held state")
	}
	loads := store.loads
	if err := renewItem(f, ids[2], 4); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads+1 {
		t.Fatalf("the command after an audit refusal loaded the whole state %d times, want once", store.loads-loads)
	}
	if storedState(t, store.flatStore).Items[ids[1]].Fields["renewed"] == "3" {
		t.Fatal("the refused commit's change was written")
	}
}

func TestAC2ARefusedCommandDigestsNoItemAndReloadsNothing(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	guarded := *f
	guarded.Guard = func(*State) error { return errDropped }
	refusals := map[string]func() error{
		"kernel": func() error { return f.update(func(*State) error { return errDropped }) },
		"guard":  func() error { return guarded.update(func(*State) error { return nil }) },
	}
	for _, by := range []string{"kernel", "guard"} {
		loads, restores, rows := store.loads, c.Restores(), store.rowReads
		var err error
		refused := allocatedBy(func() { err = refusals[by]() })
		if !errors.Is(err, errDropped) {
			t.Fatalf("AC2: the %s refusal answered %v", by, err)
		}
		if c.held == nil {
			t.Fatalf("AC2: the %s refusal dropped the held state", by)
		}
		digest := allocatedBy(func() { ManifestOf(c.held.Items) })
		if refused >= digest {
			t.Fatalf("AC2: the %s refusal allocated %d bytes, as much as one digest of every item (%d)", by, refused, digest)
		}
		if store.loads != loads || c.Restores() != restores || store.rowReads != rows {
			t.Fatalf("AC2: the %s refusal loaded %d times, restored %d and read %d rows", by, store.loads-loads, c.Restores()-restores, store.rowReads-rows)
		}
	}
	loads := store.loads
	if err := renewItem(f, ids[4], 9); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads {
		t.Fatalf("AC2: the command after the refusals loaded the state %d times", store.loads-loads)
	}
}

func allocatedBy(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A refused command that changed nothing keeps its held state: no load.
func TestACommandRefusedWithoutAChangeKeepsTheHeldState(t *testing.T) {
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	loads := store.loads
	if err := dropAfter(f, nil, nil); !errors.Is(err, errDropped) {
		t.Fatalf("the command returned %v", err)
	}
	if c.held == nil {
		t.Fatal("a refusal that changed nothing dropped the held state")
	}
	if err := renewItem(f, ids[4], 9); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads {
		t.Fatalf("the command after a refusal that changed nothing loaded the state %d times", store.loads-loads)
	}
}

// changeThenNoop changes an item it never names, then reports that it
// changed nothing (errUnchanged).
func changeThenNoop(f *Factory, id string) error {
	return f.update(func(s *State) error {
		s.Items[id].Fields["title"] = "unnamed"
		return errUnchanged
	})
}

// A no-op command (errUnchanged) on the audit's sample whose held state no
// longer matches the manifest is refused, counted as a no-op mismatch, and
// the next command reloads: the change is never written.
func TestASampledNoOpThatChangedAnItemIsRefusedAndTheStateReloaded(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	store.sampleNoop = true
	title := storedState(t, store.flatStore).Items[ids[4]].Fields["title"]
	err := changeThenNoop(f, ids[4])
	if err == nil || errors.Is(err, errUnchanged) || !strings.HasPrefix(err.Error(), "audit:") {
		t.Fatalf("the sampled no-op that changed an item answered %v, not an audit refusal", err)
	}
	if store.noopMismatches != 1 || c.held != nil {
		t.Fatalf("the mismatch was counted %d times and the held state kept: %v", store.noopMismatches, c.held != nil)
	}
	loads := store.loads
	if err := renewItem(f, ids[4], 9); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads+1 {
		t.Fatalf("the command after the refused no-op loaded the state %d times, want once", store.loads-loads)
	}
	if got := storedState(t, store.flatStore).Items[ids[4]].Fields["title"]; got != title {
		t.Fatalf("the no-op's change was written: title %q, want %q", got, title)
	}
}

func TestOnlyNoOpsAreSampled(t *testing.T) {
	f, store, ids := rowLedger(t)
	c := f.Store.(*CachedLedger)
	loads := store.loads
	for _, sampled := range []bool{false, true} {
		store.sampleNoop = sampled
		if err := f.update(func(*State) error { return errUnchanged }); !errors.Is(err, errUnchanged) {
			t.Fatalf("a clean no-op (sampled %v) answered %v", sampled, err)
		}
		if c.held == nil {
			t.Fatalf("a clean no-op (sampled %v) dropped the held state", sampled)
		}
	}
	if store.noopAudits != 2 || store.noopMismatches != 0 {
		t.Fatalf("two no-ops asked the sample %d times and found %d mismatches", store.noopAudits, store.noopMismatches)
	}
	store.sampleNoop = true
	if err := f.update(func(*State) error { return errDropped }); !errors.Is(err, errDropped) {
		t.Fatalf("the refusal answered %v", err)
	}
	if store.noopAudits != 2 {
		t.Fatal("a refusal asked the no-op sample")
	}
	if err := renewItem(f, ids[3], 5); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads {
		t.Fatalf("the no-ops and the refusal cost %d loads, want none", store.loads-loads)
	}
}
