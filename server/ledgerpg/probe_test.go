package ledgerpg

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestProbeHeadReadsTheHeadRowAndACachedFactoryFollowsAnotherWriter(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	cached := &factory.Factory{Store: factory.NewCachedLedger(store), Dir: f.Dir}
	grant(t, cached, "alice", "carol")
	head, _, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if probed, err := store.ProbeHead(); err != nil || probed != head {
		t.Fatalf("probed head %+v, the head row holds %+v: %v", probed, head, err)
	}
	other := &factory.Factory{Store: factory.NewCachedLedger(db.Store(store.ID())), Dir: f.Dir}
	grant(t, other, "dave")
	grant(t, cached, "erin")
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
