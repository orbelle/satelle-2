package factory

import (
	"slices"
	"testing"
)

func TestAC2TheViewNamesAnItemACommitChangedWithoutAnEventNamingIt(t *testing.T) {
	f := ownedLedger(t)
	touched, err := raiseConfirmed(f, "bob", StoryFile{Title: "changed by the commit"})
	if err != nil {
		t.Fatal(err)
	}
	named, err := raiseConfirmed(f, "bob", StoryFile{Title: "named by the commit"})
	if err != nil {
		t.Fatal(err)
	}
	views := map[string]*LedgerView{"the process's view": View(f), "a view that loads the store": NewLedgerView(f.ledger())}
	before := map[string]*State{}
	for name, v := range views {
		s, err := v.Current()
		if err != nil {
			t.Fatal(err)
		}
		before[name] = s
	}
	if err := f.update(func(s *State) error {
		s.touch(touched.ID)
		s.Items[touched.ID].Epoch = 7
		s.record("bob", "story.note", named.ID, "", "{}")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, v := range views {
		s, err := v.Current()
		if err != nil {
			t.Fatal(err)
		}
		if s.Sequence != before[name].Sequence+1 {
			t.Fatalf("AC2: %s moved from %d to %d, want one event", name, before[name].Sequence, s.Sequence)
		}
		changed, known := v.ChangedSince(s, before[name].Sequence)
		if !known || !slices.Contains(changed, touched.ID) {
			t.Fatalf("AC2: %s names %v as changed (known %v), want %s, which the commit changed without an event naming it", name, changed, known, touched.ID)
		}
		if _, known := v.ChangedSince(s, before[name].Sequence-1); known {
			t.Fatalf("AC2: %s claims the changes since a state it never held", name)
		}
	}
}
