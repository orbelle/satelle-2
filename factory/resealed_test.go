package factory

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

func releasedProtocol1VerifyReplica(s *State) error {
	if s == nil || s.HubID == "" || s.Integrity == "" {
		return errors.New("missing sealed hub snapshot")
	}
	_, head := ledger.Head(s.Events)
	c := *s
	c.Events, c.Integrity = nil, ""
	if s.Integrity != snapshotDigest(head, &c) {
		return errors.New("items, authority or policy do not match the integrity digest")
	}
	return validateState(s)
}

func storiesIn(t *testing.T, f *Factory) (*State, string, string) {
	t.Helper()
	kept, err := f.NewStory("bob", StoryFile{Title: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := f.NewStory("bob", StoryFile{Title: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.CancelStory("bob", gone.ID, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s, kept.ID, gone.ID
}

func TestAC4ASeal2StateResealedWithSeal1PassesTheReleasedProtocol1Check(t *testing.T) {
	s, kept, _ := storiesIn(t, newBlank(t))
	if s.Seal != SealVersion || releasedProtocol1VerifyReplica(s) == nil {
		t.Fatalf("AC4: the hub's state is sealed with seal %d and a protocol 1 client accepts it as it is", s.Seal)
	}
	integrity, entries := s.Integrity, len(s.Manifest)
	one := Resealed(s, 1)
	if err := releasedProtocol1VerifyReplica(one); err != nil {
		t.Fatalf("AC4: the seal 1 fold is refused by a protocol 1 client: %v", err)
	}
	if one.Seal != 0 || one.Manifest != nil || one.Integrity == integrity {
		t.Fatalf("AC4: the seal 1 fold carries seal %d and a manifest of %d", one.Seal, len(one.Manifest))
	}
	if s.Integrity != integrity || len(s.Manifest) != entries || VerifyReplica(s) != nil {
		t.Fatal("AC4: resealing changed the hub's own state")
	}
	if again := Resealed(one, 1); again.Integrity != one.Integrity || again == one {
		t.Fatal("AC4: a seal 1 state is resealed again, or not copied")
	}
	one.Items[kept] = &Item{ID: kept, Kind: one.Items[kept].Kind, Fields: map[string]string{"title": "changed"}}
	if releasedProtocol1VerifyReplica(one) == nil {
		t.Fatal("AC4: a changed seal 1 fold is accepted")
	}
}

func TestAC1ASeal1StateResealedWithSeal2IsVerifiedInPart(t *testing.T) {
	f := newBlank(t)
	toSealOne(t, f.Dir)
	f.sealAt = 1
	s, kept, gone := storiesIn(t, f)
	if s.Seal != 0 || s.Manifest != nil {
		t.Fatalf("AC1: the ledger is sealed with seal %d", s.Seal)
	}
	two := Resealed(s, SealVersion)
	head := HeadOf(s.Events)
	if err := checkManifestSeal(two, head.Hash, true); err != nil {
		t.Fatalf("AC1: the seal 2 fold of a seal 1 ledger: %v", err)
	}
	held := *two
	held.Events = nil
	held.Items = map[string]*Item{kept: two.Items[kept]}
	if err := VerifyPartial(head, &held, []Stub{StubOf(two.Items[gone])}); err != nil {
		t.Fatalf("AC1: VerifyPartial refuses the seal 2 fold of a seal 1 ledger: %v", err)
	}
	if s.Seal != 0 || s.Manifest != nil || VerifyReplica(s) != nil {
		t.Fatal("AC1: resealing changed the seal 1 state")
	}
}
