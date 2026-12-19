package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

func renewItem(f *Factory, id string, i int) error {
	return f.update(func(s *State) error {
		s.Items[id].Fields["renewed"] = fmt.Sprint(i)
		s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
		return nil
	})
}

func storedState(t *testing.T, store *flatStore) *State {
	t.Helper()
	s, err := Load(store)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestACommandAtTheHeadItWroteRunsOnTheHeldStateAndHashesOnlyItsOwnEvents(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 2_000)
	c := f.Store.(*CachedLedger)
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	loads, hashed, chain := store.loads, ledger.Hashed(), &c.events[0]
	const n = 20
	for i := range n {
		if err := renewItem(f, ids[i%len(ids)], i+1); err != nil {
			t.Fatal(err)
		}
	}
	if store.loads != loads {
		t.Errorf("%d commands at the head they wrote selected and decoded the state %d times", n, store.loads-loads)
	}
	if got := ledger.Hashed() - hashed; got != n {
		t.Errorf("%d one-event commands hashed %d events, not each new event once", n, got)
	}
	if &c.events[0] != chain {
		t.Error("a commit copied the event chain instead of appending to it")
	}
	if held, stored := sealedBytes(c.held), sealedBytes(Sealed(storedState(t, store))); string(held) != string(stored) {
		t.Error("the held state is not the state the store holds")
	}
}

func TestAHeadAnotherWriterMovedIsReloadedOnceAndItsEventsVerified(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 500)
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	other := &Factory{Store: NewCachedLedger(store)}
	if err := renewItem(other, ids[1], 1); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	if err := renewItem(f, ids[2], 2); err != nil {
		t.Fatal(err)
	}
	if store.loads != loads+1 {
		t.Errorf("a head another writer moved was loaded %d times, not once", store.loads-loads)
	}
	s := storedState(t, store)
	if s.Items[ids[1]].Fields["renewed"] != "1" || s.Items[ids[2]].Fields["renewed"] != "2" {
		t.Fatalf("the other writer's change or this one's is missing: %v %v", s.Items[ids[1]].Fields, s.Items[ids[2]].Fields)
	}
	loads = store.loads
	if err := renewItem(f, ids[3], 3); err != nil || store.loads != loads {
		t.Fatalf("the next command did not run on the held state (%d loads): %v", store.loads-loads, err)
	}
	if err := renewItem(other, ids[4], 4); err != nil {
		t.Fatal(err)
	}
	store.events[len(store.events)-1].Evidence += " (changed)"
	if err := renewItem(f, ids[5], 5); err == nil || !strings.Contains(err.Error(), "does not continue the chain") {
		t.Fatalf("an altered event after the held head was accepted: %v", err)
	}
}

func TestAFailedCommandLeavesNothingInTheHeldState(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 500)
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused")
	err := f.update(func(s *State) error {
		s.Items[ids[1]].Fields["title"] = "changed by a refused command"
		s.record("bob", "story.renew", ids[1], "", "{}")
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("the command was not refused: %v", err)
	}
	if err := renewItem(f, ids[2], 2); err != nil {
		t.Fatal(err)
	}
	if title := storedState(t, store).Items[ids[1]].Fields["title"]; title == "changed by a refused command" {
		t.Fatal("a refused command's change reached the store")
	}
	if title := f.Store.(*CachedLedger).held.Items[ids[1]].Fields["title"]; title == "changed by a refused command" {
		t.Fatal("a refused command's change stayed in the held state")
	}
}

func TestACommandThatMarksAnItemItChangesWithoutAnEventCommitsIt(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 500)
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	if err := f.update(func(s *State) error {
		s.touch(ids[1])
		s.Items[ids[1]].Fields["title"] = "changed and named by no event"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if title := storedState(t, store).Items[ids[1]].Fields["title"]; title != "changed and named by no event" {
		t.Fatalf("a change without an event was not committed: %q", title)
	}
}

func TestTheFirstLoadVerifiesTheWholeChain(t *testing.T) {
	_, store, _ := flatLedgerIn(t, 500)
	store.events[10].Evidence += " (changed)"
	if _, err := Load(NewCachedLedger(store)); err == nil || !strings.Contains(err.Error(), "event 11") {
		t.Fatalf("an altered event deep in the chain was accepted at the first load: %v", err)
	}
}

func TestCheckCommitRefusesAVouchedItemThatDoesNotMatchItsManifestEntry(t *testing.T) {
	_, store, ids := flatLedgerIn(t, 600)
	s := storedState(t, store)
	next := Sealed(s)
	next.vouch = &vouch{touched: []string{ids[0]}, integrity: next.Integrity}
	next.Items[ids[0]].Fields["title"] = "not what the manifest digests"
	expected, events := HeadOf(s.Events[:len(s.Events)-1]), s.Events[len(s.Events)-1:]
	if err := CheckVouchedCommit(expected, events, next); err == nil || !strings.Contains(err.Error(), ids[0]) {
		t.Fatalf("a vouched item that does not match its manifest entry was committed: %v", err)
	}
	next.vouch = nil
	if err := CheckCommit(expected, events, next); err == nil || !strings.Contains(err.Error(), ids[0]) {
		t.Fatalf("a whole-state commit with an item that does not match its manifest entry was accepted: %v", err)
	}
}

func TestEncodeCommitWritesTheStateAsMarshalledAndRefusesAnItemThatDoesNotMatchItsManifestEntry(t *testing.T) {
	_, store, ids := flatLedgerIn(t, 600)
	s := storedState(t, store)
	next := Sealed(s)
	expected, events := HeadOf(s.Events[:len(s.Events)-1]), s.Events[len(s.Events)-1:]
	body, err := EncodeCommit(expected, events, next)
	if err != nil {
		t.Fatal(err)
	}
	if want, err := json.Marshal(next); err != nil || string(body) != string(want) {
		t.Fatalf("EncodeCommit wrote other bytes than the state marshalled: %v", err)
	}
	next.vouch = &vouch{integrity: next.Integrity}
	next.Items[ids[3]].Fields["title"] = "written without an event or a mark"
	var mismatch *ItemMismatch
	if _, err := EncodeCommit(expected, events, next); !errors.As(err, &mismatch) || mismatch.Item != ids[3] {
		t.Fatalf("an item that does not match its manifest entry was encoded: %v", err)
	}
}

func TestACommandMarshalsNoWholeStateToDecideOrToSeal(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 20_000)
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	whole, err := json.Marshal(Sealed(storedState(t, store)))
	if err != nil {
		t.Fatal(err)
	}
	c := f.Store.(*CachedLedger)
	command := func(i int) func(*State) error {
		if i < 0 {
			return func(*State) error { return nil }
		}
		return func(s *State) error {
			s.Items[ids[i%len(ids)]].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", ids[i%len(ids)], "", "{}")
			return nil
		}
	}
	for i := -1; i < 20; i++ {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		before, chain, stored := ms.TotalAlloc, cap(c.events), cap(store.events)
		if err := f.update(command(i)); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&ms)
		if cap(c.events) != chain || cap(store.events) != stored {
			continue
		}
		if got := ms.TotalAlloc - before; got > uint64(len(whole))/8 {
			t.Fatalf("command %d allocated %d bytes against a whole state of %d bytes: it marshalled the state", i, got, len(whole))
		}
	}
}

type probeHook struct {
	*flatStore
	probe func()
}

func (p *probeHook) ProbeHead() (Head, error) {
	if hook := p.probe; hook != nil {
		p.probe = nil
		hook()
	}
	return p.flatStore.ProbeHead()
}

func hookedLedger(t *testing.T) (*Factory, *CachedLedger, *probeHook, *flatStore, []string) {
	t.Helper()
	f, store, ids := flatLedgerIn(t, 600)
	c := f.Store.(*CachedLedger)
	hook := &probeHook{flatStore: store}
	c.Store = hook
	if err := renewItem(f, ids[0], 1); err != nil {
		t.Fatal(err)
	}
	if c.held == nil {
		t.Fatal("the command did not leave its state held")
	}
	return f, c, hook, store, ids
}

func commitBeside(t *testing.T, c *CachedLedger, store *flatStore, id string) {
	t.Helper()
	s := storedState(t, store)
	s.Items[id].Fields["beside"] = "written beside the held state"
	if err := c.Commit(HeadOf(s.Events), nil, Sealed(s)); err != nil {
		t.Fatal(err)
	}
}

func besideOf(t *testing.T, f *Factory, id string) string {
	t.Helper()
	var seen string
	if err := f.update(func(s *State) error {
		seen = s.Items[id].Fields["beside"]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestAPanicWhileProbingTheHeadLeavesTheCacheUsable(t *testing.T) {
	f, c, hook, store, ids := hookedLedger(t)
	hook.probe = func() { panic("the probe failed") }
	panicked := func() (p any) {
		defer func() { p = recover() }()
		_ = renewItem(f, ids[0], 2)
		return nil
	}()
	if panicked != "the probe failed" {
		t.Fatalf("the probe's panic did not reach the caller: %v", panicked)
	}
	if c.lent {
		t.Fatal("the probe's panic left the chain lent")
	}
	if err := renewItem(f, ids[0], 3); err != nil {
		t.Fatal(err)
	}
	if got := storedState(t, store).Items[ids[0]].Fields["renewed"]; got != "3" {
		t.Fatalf("the command after the panic stored %q", got)
	}
}

func TestACommitAtTheSameHeadWhileTheHeadIsProbedIsNotHiddenByTheHeldState(t *testing.T) {
	f, c, hook, store, ids := hookedLedger(t)
	hook.probe = func() { commitBeside(t, c, store, ids[1]) }
	if got := besideOf(t, f, ids[1]); got == "" {
		t.Fatal("a command ran on the state held before a commit made while it probed the head")
	}
}

func TestACommitAtTheSameHeadWhileTheStateIsLentIsNotHiddenWhenItIsReturned(t *testing.T) {
	f, c, _, store, ids := hookedLedger(t)
	s, _, done, err := c.hold()
	if err != nil {
		t.Fatal(err)
	}
	commitBeside(t, c, store, ids[1])
	done(s, true)
	if c.held != nil {
		t.Fatal("a state lent before a commit was held again when it was returned")
	}
	if got := besideOf(t, f, ids[1]); got == "" {
		t.Fatal("a command ran on the state lent before a commit at the same head")
	}
}

func TestAStateLentBeforeAReloadAtTheSameHeadIsNotHeldAgain(t *testing.T) {
	for _, dropped := range []bool{true, false} {
		t.Run(fmt.Sprintf("dropped=%v", dropped), func(t *testing.T) {
			f, c, _, store, ids := hookedLedger(t)
			s, _, done, err := c.hold()
			if err != nil {
				t.Fatal(err)
			}
			if dropped {
				c.Drop()
			}
			beside := storedState(t, store)
			beside.Items[ids[1]].Fields["beside"] = "written beside the held state"
			if err := store.Commit(HeadOf(beside.Events), nil, Sealed(beside)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := c.loadFull(); err != nil {
				t.Fatal(err)
			}
			done(s, true)
			if c.held != nil {
				t.Fatal("a state lent before a reload was held again at the same head")
			}
			if got := besideOf(t, f, ids[1]); got == "" {
				t.Fatal("a command ran on the state lent before the reload")
			}
		})
	}
}

func TestACommandRefusedAfterChangingTheStateIsNotHeld(t *testing.T) {
	refused := errors.New("refused after a change")
	for _, c := range []struct {
		name   string
		audit  bool
		change func(*State, []string)
	}{
		{"a marked item's field", false, func(s *State, ids []string) { s.Items[ids[1]].Fields["title"] = "dirty"; s.touch(ids[1]) }},
		{"a recorded event", false, func(s *State, ids []string) { s.record("bob", "story.renew", ids[1], "", "{}") }},
		{"a marked item deleted", false, func(s *State, ids []string) { delete(s.Items, ids[1]); s.touch(ids[1]) }},
		{"a marked item set to nil", false, func(s *State, ids []string) { s.Items[ids[1]] = nil; s.touch(ids[1]) }},
		{"the drivers", false, func(s *State, ids []string) {
			s.Drivers = map[string]*DriverReport{"host-z": {Host: "host-z", Holder: "bob", MaxParallel: 1, At: 1}}
		}},
		{"the sequence without an event", false, func(s *State, ids []string) { s.Sequence++ }},
		{"an unmarked item's field", true, func(s *State, ids []string) { s.Items[ids[1]].Fields["title"] = "dirty" }},
		{"one unmarked item deleted and another inserted", true, func(s *State, ids []string) {
			delete(s.Items, ids[1])
			s.Items["sto_inserted"] = &Item{ID: "sto_inserted", Kind: "story", Fields: map[string]string{"title": "dirty"}}
		}},
		{"an existing event in place", true, func(s *State, ids []string) { s.Events[5].Evidence = "dirty" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, store, ids := flatLedgerIn(t, 600)
			store.movingHead = true
			if err := renewItem(f, ids[0], 0); err != nil {
				t.Fatal(err)
			}
			title, evidence := storedState(t, store).Items[ids[1]].Fields["title"], storedState(t, store).Events[5].Evidence
			loads := store.loads
			err := f.update(func(s *State) error {
				c.change(s, ids)
				return refused
			})
			if !errors.Is(err, refused) || strings.Contains(err.Error(), "audit:") != c.audit {
				t.Fatalf("the command was not refused as expected (audit %v): %v", c.audit, err)
			}
			var seen string
			if err := f.update(func(s *State) error {
				it := s.Items[ids[1]]
				switch {
				case it == nil:
					seen = "no item"
				case it.Fields["title"] != title, s.Items["sto_inserted"] != nil, s.Drivers["host-z"] != nil,
					s.Sequence != uint64(len(s.Events)), s.Events[5].Evidence != evidence:
					seen = "the refused change"
				}
				s.Items[ids[2]].Fields["renewed"] = "after"
				s.record("bob", "story.renew", ids[2], "", "{}")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if seen != "" {
				t.Fatalf("the command after the refused one saw %s", seen)
			}
			if store.loads != loads+1 {
				t.Fatalf("the command after a refused one that changed the state loaded it %d times, not once", store.loads-loads)
			}
			got := storedState(t, store)
			if it := got.Items[ids[1]]; it == nil || it.Fields["title"] != title || got.Items["sto_inserted"] != nil || got.Drivers["host-z"] != nil ||
				got.Sequence != uint64(len(got.Events)) || got.Events[5].Evidence != evidence || got.Items[ids[2]].Fields["renewed"] != "after" {
				t.Fatal("a refused command's change reached the store, or the command after it did not")
			}
		})
	}
}

func TestTheAuditRefusesToKeepAStateARefusedCommandChangedUnmarked(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 600)
	store.movingHead = true
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	refused := errors.New("refused after a change")
	err := f.update(func(s *State) error {
		s.Items[ids[1]].Fields["renewed"] = "unmarked"
		return refused
	})
	if !errors.Is(err, refused) || !strings.Contains(err.Error(), "audit:") {
		t.Fatalf("the audit did not name a refused command that changed an item it neither named nor marked: %v", err)
	}
	var seen string
	if err := f.update(func(s *State) error {
		seen = s.Items[ids[1]].Fields["renewed"]
		return renewIn(s, ids[2])
	}); err != nil {
		t.Fatal(err)
	}
	if seen == "unmarked" || store.loads != loads+1 || storedState(t, store).Items[ids[1]].Fields["renewed"] == "unmarked" {
		t.Fatalf("after the audit refused to keep the state, the next command saw %q and loaded it %d times, not once", seen, store.loads-loads)
	}
}

func renewIn(s *State, id string) error {
	s.Items[id].Fields["renewed"] = "renewed"
	s.record("bob", "story.renew", id, "", "{}")
	return nil
}

func TestARefusedCommandLeavesNeitherItsMarksNorItsObservationLogToTheNext(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 600)
	store.movingHead = true
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	var attached ObservationLog
	if err := f.update(func(s *State) error {
		attached = s.obs
		return renewIn(s, ids[3])
	}); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	refused := errors.New("item is leased elsewhere")
	foreign := fileLog{"refused-command-observations"}
	for range 5 {
		if err := f.update(func(s *State) error {
			s.Items[ids[1]].Fields["title"] = s.Items[ids[1]].Fields["title"]
			s.touch(ids[1])
			s.touch(ids[2])
			s.obs = foreign
			return refused
		}); !errors.Is(err, refused) {
			t.Fatalf("the command was not refused: %v", err)
		}
	}
	var marked int
	var obs ObservationLog
	if err := f.update(func(s *State) error {
		marked, obs = len(s.marked), s.obs
		return renewIn(s, ids[4])
	}); err != nil {
		t.Fatal(err)
	}
	if marked != 0 || obs != attached || store.loads != loads {
		t.Fatalf("after 5 refused commands that touched items and set an observation log, the next command began with %d marks and log %v (want %v), and %d loads", marked, obs, attached, store.loads-loads)
	}
}

func TestARefusedCommandThatChangedNothingKeepsTheHeldState(t *testing.T) {
	f, store, ids := flatLedgerIn(t, 600)
	store.movingHead = true
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	refused := errors.New("item is leased elsewhere")
	for i := range 5 {
		if err := f.update(func(s *State) error {
			if s.Items[ids[i]] == nil {
				return nil
			}
			return refused
		}); !errors.Is(err, refused) {
			t.Fatalf("the command was not refused: %v", err)
		}
		if err := renewItem(f, ids[i], i); err != nil {
			t.Fatal(err)
		}
	}
	if store.loads != loads {
		t.Fatalf("5 refused commands and 5 committed after them loaded the whole state %d times", store.loads-loads)
	}
}

func TestASnapshotTakenWhileACommandRunsCostsTheNextCommandNoLoad(t *testing.T) {
	refused := errors.New("item is leased elsewhere")
	for _, c := range []struct {
		name       string
		movingHead bool
		refuse     bool
		loads      int
	}{
		{"beside a committing command, head moves with the state", true, false, 1},
		{"beside a refused command, head moves with the state", true, true, 1},
		{"beside a committing command, the state may change at the head", false, false, 2},
		{"beside a refused command, the state may change at the head", false, true, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, store, ids := flatLedgerIn(t, 600)
			store.movingHead = c.movingHead
			if err := renewItem(f, ids[0], 0); err != nil {
				t.Fatal(err)
			}
			loads := store.loads
			err := f.update(func(s *State) error {
				if _, err := f.Snapshot(); err != nil {
					return err
				}
				if c.refuse {
					return refused
				}
				return renewIn(s, ids[1])
			})
			if c.refuse != errors.Is(err, refused) || !c.refuse && err != nil {
				t.Fatalf("the command beside a snapshot returned %v", err)
			}
			var seen string
			if err := f.update(func(s *State) error {
				seen = s.Items[ids[1]].Fields["renewed"]
				return renewIn(s, ids[2])
			}); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: "", false: "renewed"}[c.refuse]; seen != want {
				t.Fatalf("the command after it saw renewed %q, want %q", seen, want)
			}
			if store.loads != loads+c.loads {
				t.Fatalf("a snapshot beside a command and the command after it loaded the whole state %d times, want %d", store.loads-loads, c.loads)
			}
		})
	}
}
