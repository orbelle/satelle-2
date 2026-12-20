package factory

import (
	"fmt"
	"testing"
)

func renewOne(t *testing.T, f *Factory, ids []string, i int) {
	t.Helper()
	id := ids[i%len(ids)]
	if err := f.update(func(s *State) error {
		s.Items[id].Fields["renewed"] = fmt.Sprint(i)
		s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type viewedFlat struct {
	f     *Factory
	store *flatStore
	v     *LedgerView
	ids   []string
}

func viewedFlatLedger(t *testing.T, events, every int) viewedFlat {
	t.Helper()
	f, store, ids := flatLedgerEvery(t, events, every)
	store.movingHead = true
	v := View(f)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	renewOne(t, f, ids, 0)
	if _, err := v.Current(); err != nil {
		t.Fatal(err)
	}
	return viewedFlat{f, store, v, ids}
}

func readTimes(t *testing.T, v *LedgerView, n int) {
	t.Helper()
	for range n {
		if _, err := v.Current(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadsAtAnUnchangedHeadAndAfterThisProcesssCommitsLoadNothingFromTheStore(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	for _, events := range []int{1_000, 10_000} {
		x := viewedFlatLedger(t, events, 50)
		stored, beyond, own := x.store.loads, x.v.Loads(), x.v.Own()
		const reads, commits = 100, 50
		readTimes(t, x.v, reads)
		for i := range commits {
			renewOne(t, x.f, x.ids, i)
			readTimes(t, x.v, 1)
		}
		if x.store.loads != stored || x.v.Loads() != beyond {
			t.Errorf("at %d events %d reads at an unchanged head and %d one-event commands each with the read after it loaded the state from the store %d times and read beyond the head %d times", events, reads, commits, x.store.loads-stored, x.v.Loads()-beyond)
		}
		if x.v.Own() != own+commits {
			t.Errorf("at %d events the view took %d of the %d commits this process made from the commit", events, x.v.Own()-own, commits)
		}
	}
}

func TestAReadAfterAnotherWritersCommitLoadsTheStateOnceAndReadsBeyondTheHeadOnce(t *testing.T) {
	audit := auditTouched
	auditTouched = false
	defer func() { auditTouched = audit }()
	for _, events := range []int{1_000, 10_000} {
		x := viewedFlatLedger(t, events, 50)
		other := &Factory{Store: NewCachedLedger(x.store)}
		renewOne(t, other, x.ids, 0)
		readTimes(t, x.v, 1)
		const commits = 50
		stored, beyond, own := x.store.loads, x.v.Loads(), x.v.Own()
		for i := range commits {
			renewOne(t, other, x.ids, i+1)
			readTimes(t, x.v, 1)
		}
		if x.v.Loads() != beyond+commits || x.v.Own() != own {
			t.Errorf("at %d events %d reads after another writer's commit read beyond the head %d times and took %d states from a commit of this process", events, commits, x.v.Loads()-beyond, x.v.Own()-own)
		}
		if x.store.loads != stored+commits {
			t.Errorf("at %d events %d reads after another writer's commit loaded the state from the store %d times, not once each", events, commits, x.store.loads-stored)
		}
	}
}
