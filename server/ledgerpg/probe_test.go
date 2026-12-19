package ledgerpg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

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
