package factory

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func viewedLedger(t *testing.T) (*Factory, *flatStore, *LedgerView, []string) {
	t.Helper()
	f, store, ids := flatLedgerIn(t, 600)
	v := View(f)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	if err := renewItem(f, ids[0], 0); err != nil {
		t.Fatal(err)
	}
	return f, store, v, ids
}

func withoutEvents(t *testing.T, s *State) string {
	t.Helper()
	c := *s
	c.Events = nil
	b, err := json.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAReadAtAnUnchangedHeadReadsOnlyTheHead(t *testing.T) {
	_, store, v, _ := viewedLedger(t)
	loads, viewLoads := store.loads, v.Loads()
	for range 5 {
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
	if store.loads != loads || v.Loads() != viewLoads {
		t.Fatalf("reads at an unchanged head loaded the state %d times and read beyond the head %d times", store.loads-loads, v.Loads()-viewLoads)
	}
}

func TestTheServersOwnCommitHandsTheViewTheStateTheStoreHolds(t *testing.T) {
	f, store, v, ids := viewedLedger(t)
	loads, viewLoads, own := store.loads, v.Loads(), v.Own()
	if err := f.update(func(s *State) error {
		s.Items[ids[1]].Fields["renewed"] = "named"
		s.record("bob", "story.renew", ids[1], "", "{}")
		s.touch(ids[2])
		s.Items[ids[2]].Fields["renewed"] = "marked"
		delete(s.Items, ids[3])
		s.record("bob", "story.remove", ids[3], "", "{}")
		if s.Drivers == nil {
			s.Drivers = map[string]*DriverReport{}
		}
		s.Drivers["host-a"] = &DriverReport{Host: "host-a", Holder: "bob", MaxParallel: 2, At: 1}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if store.loads != loads || v.Loads() != viewLoads || v.Own() != own+1 {
		t.Fatalf("the view loaded the state %d times and read beyond the head %d times after a commit this process made", store.loads-loads, v.Loads()-viewLoads)
	}
	want := storedState(t, store)
	if HeadOf(got.Events) != HeadOf(want.Events) || len(got.Events) != len(want.Events) {
		t.Fatalf("the view holds head %+v, the store %+v", HeadOf(got.Events), HeadOf(want.Events))
	}
	if withoutEvents(t, got) != withoutEvents(t, want) {
		t.Fatal("the state the view took from the commit is not the state the store holds")
	}
	if err := verifyState(got, HeadOf(got.Events)); err != nil {
		t.Fatalf("the state the view took from the commit does not verify: %v", err)
	}
}

func TestAStateTheViewReturnedDoesNotChangeWithTheNextCommand(t *testing.T) {
	f, _, v, ids := viewedLedger(t)
	before, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.update(func(s *State) error {
		s.Drivers = map[string]*DriverReport{"host-a": {Host: "host-a", Holder: "bob", MaxParallel: 2, At: 1}}
		s.record("bob", "story.renew", ids[1], "", "{}")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if before, err = v.Current(); err != nil {
		t.Fatal(err)
	}
	was := withoutEvents(t, before)
	if err := renewItem(f, ids[0], 1); err != nil {
		t.Fatal(err)
	}
	if err := f.update(func(s *State) error {
		s.Drivers["host-a"].At = 2
		s.Items[ids[1]].Fields["renewed"] = "again"
		s.record("bob", "story.renew", ids[1], "", "{}")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if withoutEvents(t, before) != was {
		t.Fatal("a state the view returned changed with the commands after it")
	}
	after, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if after.Items[ids[0]].Fields["renewed"] != "1" || after.Drivers["host-a"].At != 2 || after.Sequence != before.Sequence+2 {
		t.Fatalf("the view did not move with the commands: sequence %d after %d", after.Sequence, before.Sequence)
	}
}

func TestAHeadAnotherWriterMovedIsVerifiedOntoTheViewsChain(t *testing.T) {
	_, store, v, ids := viewedLedger(t)
	other := &Factory{Store: NewCachedLedger(store)}
	if err := renewItem(other, ids[1], 7); err != nil {
		t.Fatal(err)
	}
	loads, viewLoads := store.loads, v.Loads()
	got, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if store.loads != loads+1 || v.Loads() != viewLoads+1 {
		t.Fatalf("a head another writer moved was loaded %d times and read beyond the head %d times, not once each", store.loads-loads, v.Loads()-viewLoads)
	}
	if got.Items[ids[1]].Fields["renewed"] != "7" {
		t.Fatal("the view does not hold the other writer's change")
	}
	if err := renewItem(other, ids[1], 8); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.events[len(store.events)-1].Evidence = fmt.Sprintf("{%q:9}", "i")
	store.mu.Unlock()
	if _, err := v.Current(); err == nil || !strings.Contains(err.Error(), "event") {
		t.Fatalf("a changed event another writer appended was served: %v", err)
	}
}

func TestACommitThatResealsTheWholeStateIsLoadedByTheView(t *testing.T) {
	f, store, v, _ := viewedLedger(t)
	if err := f.update(func(s *State) error {
		s.Authority["carol"] = kernel.Principal{Roles: []string{"reviewer"}, Person: true}
		s.record("bob", "principal.add", "carol", "", "{}")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if withoutEvents(t, got) != withoutEvents(t, storedState(t, store)) {
		t.Fatal("the view does not hold the state the store holds after a whole reseal")
	}
	if _, ok := got.Authority["carol"]; !ok {
		t.Fatal("the view does not hold the new principal")
	}
}
