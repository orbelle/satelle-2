package factory

import (
	"errors"
	"slices"
	"testing"
)

// The production bug at 2.2.208 (cnd_fdc664d2): unparking a candidate the
// integration could not trace, while another candidate of the member holds
// the train, recorded the landing and cleared Untraceable before it was
// refused for the lock. The refused command left the candidate changed in
// the hub's memory with no event, and the next commit was refused (whole
// re-hash) or, on item rows, wrote it once a commit named the item. Now the
// lock is checked first: the item and the landings are unchanged, in the
// held state too, and the next commit is accepted.
func TestARefusedUnparkOfAnUntraceableCandidateChangesNothing(t *testing.T) {
	audit := auditTouched
	auditTouched = false // as in production: only the held state's own checks
	defer func() { auditTouched = audit }()
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	held, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", held.ID, 1, TrainStep{Step: StepHold, Cause: "interaction"}); err != nil {
		t.Fatal(err)
	}
	b := approvedStory(t, f, revD)
	running, err := f.OpenTrain("m2", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{b}})
	if err != nil {
		t.Fatal(err)
	}
	// The held candidate's integration is untraceable at revE, which the
	// member's landings already carry: recording it again changes no header.
	if err := f.update(func(s *State) error {
		it := s.Items[held.ID]
		tr := it.Train.clone()
		tr.Untraceable = revE
		it.Train = tr
		s.recordLanding(it.Member, revE, false)
		s.record("m1", OpTrainStep, it.ID, it.Station, mustJSON(map[string]any{"step": StepUntraceable, "main": revE}))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hosted := &Factory{Dir: f.Dir, Clock: f.Clock, Store: NewCachedLedger(f.ledger())}
	if err := hosted.update(func(s *State) error { return errUnchanged }); !errors.Is(err, errUnchanged) {
		t.Fatal(err) // warms the held state
	}
	before, err := hosted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	was, landings := ItemDigest(before.Items[held.ID]), slices.Clone(before.Traceable[before.Items[held.ID].Member].Landings)

	if _, err := hosted.UnparkItem("bob", held.ID, "retry"); !errors.Is(err, ErrTrainLocked) {
		t.Fatalf("unpark while %s runs: %v", running.ID, err)
	}
	c := hosted.Store.(*CachedLedger)
	if c.held != nil {
		if it := c.held.Items[held.ID]; ItemDigest(it) != was || it.Train.Untraceable != revE {
			t.Fatal("the refused unpark left the candidate changed in memory")
		}
		if got := c.held.Traceable[c.held.Items[held.ID].Member].Landings; !slices.Equal(got, landings) {
			t.Fatalf("the refused unpark changed the landings in memory: %v, want %v", got, landings)
		}
	}
	// The next commit naming the candidate is accepted and writes it as it was.
	if err := hosted.update(func(s *State) error {
		s.record("bob", "story.note", held.ID, s.Items[held.ID].Station, "{}")
		return nil
	}); err != nil {
		t.Fatalf("the next commit after the refused unpark: %v", err)
	}
	after, err := hosted.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := after.Items[held.ID]; ItemDigest(it) != was || it.Train.Untraceable != revE || it.Hold == nil {
		t.Fatalf("the candidate changed: untraceable %q, hold %v", it.Train.Untraceable, it.Hold)
	}
	if got := after.Traceable[after.Items[held.ID].Member].Landings; !slices.Equal(got, landings) {
		t.Fatalf("the landings changed: %v, want %v", got, landings)
	}
}
