package ledgerpg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

type countingStore struct {
	*Store
	loads int
}

func (c *countingStore) LoadHead() (factory.Head, *factory.State, error) {
	c.loads++
	return c.Store.LoadHead()
}

func TestProbeHeadReadsTheHeadRowAndACachedFactoryFollowsAnotherWriter(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	counted := &countingStore{Store: store}
	cached := &factory.Factory{Store: factory.NewCachedLedger(counted), Dir: f.Dir}
	grant(t, cached, "alice")
	loads := counted.loads
	grant(t, cached, "carol")
	if counted.loads != loads {
		t.Errorf("a command at the head this process wrote loaded the state %d times from Postgres", counted.loads-loads)
	}
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if probed, err := store.ProbeHead(); err != nil || probed != head {
		t.Fatalf("probed head %+v, the head row holds %+v: %v", probed, head, err)
	}
	other := &factory.Factory{Store: factory.NewCachedLedger(db.Store(store.ID())), Dir: f.Dir}
	grant(t, other, "dave")
	loads = counted.loads
	grant(t, cached, "erin")
	if counted.loads != loads+1 {
		t.Errorf("a head another writer moved was loaded %d times, not once", counted.loads-loads)
	}
	s, err := factory.Load(db.Store(store.ID()))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "carol", "dave", "erin"} {
		if _, ok := s.Authority[name]; !ok {
			t.Errorf("principal %s is missing from the stored state: %v", name, s.Authority)
		}
	}
	if _, err := db.Store("hub_unknown").ProbeHead(); !errors.Is(err, ErrNoLedger) {
		t.Fatalf("a factory without a ledger probed: %v", err)
	}
}

func loggedDB(t *testing.T) (*DB, func() string) {
	t.Helper()
	var mu sync.Mutex
	var logs []string
	db, err := Open(context.Background(), pgtest.Schema(t), func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	})
	if err != nil {
		t.Fatal(err)
	}
	db.SetAudit(1) // tests audit every commit
	t.Cleanup(db.Close)
	return db, func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(logs, "\n")
	}
}

func TestACommitRefusedForASealThatDoesNotMatchIsLogged(t *testing.T) {
	db, logged := loggedDB(t)
	store, _ := initFactory(t, db)
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	next := factory.Sealed(s)
	next.Integrity = "sha256:" + strings.Repeat("0", 64)
	if err := store.Commit(factory.HeadOf(s.Events), nil, next); err == nil {
		t.Fatal("a state whose seal does not match was committed")
	}
	if warned := logged(); !strings.Contains(warned, "refused a commit to factory "+store.ID()+" by the command (no event)") || !strings.Contains(warned, "does not match the seal") {
		t.Fatalf("the refusal was not logged naming the factory and the reason: %q", warned)
	}
}

// The whole-state check is the store's audit, on for every commit in tests
// and sampled in production: a commit otherwise checks and writes only the
// items its transaction touched (story sto_01d454b7).
func TestAMissedTouchIsRefusedLoggedAndReloadedWithoutStoringAStaleManifest(t *testing.T) {
	db, logged := loggedDB(t)
	store, f := initFactory(t, db)
	counted := &countingStore{Store: store}
	hosted := &factory.Factory{Store: factory.NewCachedLedger(counted), Dir: f.Dir}
	missed, err := hosted.NewStory("bob", factory.StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	hosted.Guard = func(s *factory.State) error {
		s.Items[missed.ID].Fields["title"] = "written without an event or a mark"
		return nil
	}
	_, err = hosted.NewStory("bob", factory.StoryFile{Title: "two"})
	if !errors.As(err, new(*factory.ItemMismatch)) {
		t.Fatalf("a commit with an item it did not name or mark was not refused as a manifest mismatch: %v", err)
	}
	if warned := logged(); !strings.Contains(warned, missed.ID) || !strings.Contains(warned, store.ID()) || !strings.Contains(warned, "story.new") {
		t.Errorf("the refusal's warning does not name the item, the factory and the command: %q", warned)
	}
	hosted.Guard = nil
	loads := counted.loads
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "three"}); err != nil {
		t.Fatalf("the command after the refusal did not run on a reloaded state: %v", err)
	}
	if counted.loads != loads+1 {
		t.Errorf("the refusal was followed by %d loads, not one reload", counted.loads-loads)
	}
	s, err := factory.Load(db.Store(store.ID()))
	if err != nil {
		t.Fatalf("the stored state does not verify: %v", err)
	}
	if title := s.Items[missed.ID].Fields["title"]; title != "one" {
		t.Fatalf("the unmarked write reached the store: %q", title)
	}
	if err := db.Store(store.ID()).verify(); err != nil {
		t.Fatalf("a restart's full check refuses the stored ledger: %v", err)
	}
}

// A refused command that deleted one unmarked item and inserted another
// leaves no held state: every held item is digested again after a refusal,
// so the next command runs on one reload, commits, and the swap never
// reaches the store (before, the swap was held and the next commit was
// refused as a manifest mismatch).
func TestAC2ARefusedCommandThatSwappedUnmarkedItemsIsCaughtByTheCommitAuditAndNeverStored(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	counted := &countingStore{Store: store}
	hosted := &factory.Factory{Store: factory.NewCachedLedger(counted), Dir: f.Dir}
	gone, err := hosted.NewStory("bob", factory.StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	hosted.Guard = func(s *factory.State) error {
		delete(s.Items, gone.ID)
		s.Items["sto_inserted"] = &factory.Item{ID: "sto_inserted", Kind: "story", Fields: map[string]string{"title": "inserted"}}
		return nil
	}
	loads := counted.loads
	if _, err := hosted.Renew("bob", gone.ID, 1); err == nil {
		t.Fatal("a renewal of a story no one leases was not refused")
	}
	hosted.Guard = nil
	if counted.loads != loads {
		t.Errorf("AC2: the refusal reloaded the state %d times", counted.loads-loads)
	}
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "two"}); err == nil || !strings.Contains(err.Error(), "whole-state audit") {
		t.Fatalf("AC2: the commit after a refusal that swapped unmarked items was not refused by the commit audit: %v", err)
	}
	loads = counted.loads
	if _, err := hosted.NewStory("bob", factory.StoryFile{Title: "three"}); err != nil {
		t.Fatalf("the command after the audit's refusal did not run on a reloaded state: %v", err)
	}
	if counted.loads != loads+1 {
		t.Errorf("the audit's refusal was followed by %d loads, not one reload", counted.loads-loads)
	}
	s, err := factory.Load(db.Store(store.ID()))
	if err != nil {
		t.Fatalf("the stored state does not verify: %v", err)
	}
	if s.Items[gone.ID] == nil || s.Items["sto_inserted"] != nil {
		t.Fatal("the refused command's swap of unmarked items reached the store")
	}
	if err := db.Store(store.ID()).verify(); err != nil {
		t.Fatalf("a restart's full check refuses the stored ledger: %v", err)
	}
}

func TestTheHostedViewReadsOnlyTheHeadAndTakesTheServersOwnCommit(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	counted := &countingStore{Store: store}
	hosted := &factory.Factory{Store: factory.NewCachedLedger(counted), Dir: f.Dir}
	grant(t, hosted, "alice")
	v := factory.View(hosted)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	loads, own := counted.loads, v.Own()
	for range 5 {
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
	story, err := hosted.NewStory("bob", factory.StoryFile{Title: "read without a load"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := v.Current()
	if err != nil {
		t.Fatal(err)
	}
	if counted.loads != loads || v.Own() != own+1 {
		t.Fatalf("reads at an unchanged head and after the server's own command loaded the state %d times and took %d states from the commit", counted.loads-loads, v.Own()-own)
	}
	if s.Items[story.ID] == nil {
		t.Fatal("the view does not hold the server's own command")
	}
	stored, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	if factory.HeadOf(stored.Events) != factory.HeadOf(s.Events) || stored.Integrity != s.Integrity {
		t.Fatal("the view's state is not the state Postgres holds")
	}
}

func TestACommitWithoutAnEventIsRefusedSoTheHeadMovesWithTheState(t *testing.T) {
	db, _ := newDB(t)
	store, _ := initFactory(t, db)
	if !store.HeadMovesWithState() {
		t.Fatal("the Postgres store does not say its head moves with the state")
	}
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	s.Drivers = map[string]*factory.DriverReport{"host-a": {Host: "host-a", Holder: "bob", MaxParallel: 1, At: 1}}
	if err := store.Commit(factory.HeadOf(s.Events), nil, factory.Sealed(s)); err == nil || !strings.Contains(err.Error(), "only with an event") {
		t.Fatalf("a commit that changes the state without an event was accepted: %v", err)
	}
}

func TestTheHeadRowRefusesAnUpdateThatDoesNotRaiseItsSequenceAndADelete(t *testing.T) {
	db, _ := newDB(t)
	store, _ := initFactory(t, db)
	before, err := store.ProbeHead()
	if err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, change := range []string{
		"UPDATE hub_heads SET state = state WHERE factory = $1",
		"UPDATE hub_heads SET seq = seq - 1 WHERE factory = $1",
		"DELETE FROM hub_heads WHERE factory = $1",
	} {
		_, err := db.pool.Exec(c, change, store.ID())
		if err == nil || !strings.Contains(err.Error(), "hub_heads: the head of factory") {
			t.Errorf("%s was not refused by the hub_heads trigger: %v", change, err)
		}
	}
	if after, err := store.ProbeHead(); err != nil || after != before {
		t.Fatalf("the head moved from %+v to %+v: %v", before, after, err)
	}
}
