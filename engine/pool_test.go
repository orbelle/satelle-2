package engine

import "testing"

func TestASecondCallOfThePoolIsRefusedUntilTheFirstIsAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	start := func(id string) error {
		return w.book.CallsPool(PoolCall{ID: id, Act: PoolStart, Role: "builder", Host: "host 1", Reason: "work waits"}, satelle)
	}
	w.must(start("one"))
	w.refused(start("two"), "it is still asked to start builder")
	another, err := Open(w.store, "host", w.now)
	w.must(err)
	w.refused(another.CallsPool(PoolCall{ID: "three", Act: PoolStop, Machine: "builder-1"}, satelle), "it is still asked to start builder")
	w.refused(w.book.PoolAnswered("two", Passed, "it comes", satelle), "not asked anything under two")
	w.must(w.book.PoolAnswered("one", Passed, "it comes", satelle))
	w.refused(w.book.PoolAnswered("one", Passed, "it comes", satelle), "not asked anything under one")
	w.must(another.CallsPool(PoolCall{ID: "three", Act: PoolStop, Machine: "builder-1"}, satelle))
}

func TestNoWorkStartsOnAMachineWithAnOpenStopAndNoStopOnOneWithWork(t *testing.T) {
	t.Parallel()
	for act, is := range map[string]string{PoolStop: "stopped", PoolReplace: "replaced"} {
		w := newWorld(t, far())
		takes := func(id string) error {
			return w.book.CallsPool(PoolCall{ID: id, Act: act, Machine: "builder-1", Worker: "host 2"}, satelle)
		}
		for _, id := range []string{"sto_1", "sto_2"} {
			w.must(w.book.Create(id, Created{Title: id, Revision: Revision{ID: "r"}}, owner))
		}
		w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 2"))
		w.refused(takes("one"), "builder-1 is not "+is+": it works on sto_1")
		w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
		w.must(takes("one"))
		next := w.starting("sto_2", "")
		w.refused(w.book.Do(next, satelle, "host 2"), "builder-1 is being "+is)
		w.must(w.book.begins(next, satelle, "host 2", Author{}, true))
		w.must(w.book.Finish(w.item("sto_2").Open[""].Answer(Failed, "again"), satelle))
		w.must(w.book.PoolAnswered("one", Cannot, "it stays", satelle))
		w.must(w.book.Create("sto_3", Created{Title: "three", Revision: Revision{ID: "r"}}, owner))
		w.must(w.book.Do(w.starting("sto_3", ""), satelle, "host 2"))
	}
}

func TestTheReleaseAtTheJoiningAndTheOpenReplacementFollowFromTheLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, far())
	roll := func() Roll {
		t.Helper()
		another, err := Open(w.store, "host", w.now)
		w.must(err)
		return another.f.state.Roll
	}
	calls := func(id, act, machine, worker string) {
		t.Helper()
		w.must(w.book.CallsPool(PoolCall{ID: id, Act: act, Role: "builder", Machine: machine, Worker: worker, Reason: "it is old"}, satelle))
	}
	w.must(w.book.PoolJoined(PoolJoin{"builder-1", "host 2", "builder", "2.3.1"}, satelle))
	w.must(w.book.PoolJoined(PoolJoin{"builder-2", "host 3", "builder", "2.3.1"}, satelle))
	calls("one", PoolReplace, "builder-1", "host 2")
	w.must(w.book.PoolNotCalled("one", "it has work", satelle))
	if r := roll(); r.Renewal != nil || r.Joined["host 2"].Release != "2.3.1" {
		t.Errorf("after a call that was not made the ledger gives %+v", r)
	}
	calls("two", PoolReplace, "builder-1", "host 2")
	w.must(w.book.PoolAnswered("two", Failed, "the limit is reached", satelle))
	if r := roll(); r.Renewal == nil || !r.Renewal.Failed || r.Joined["host 2"].Machine != "builder-1" {
		t.Errorf("after a refusal the ledger gives %+v", r)
	}
	calls("three", PoolStop, "builder-1", "host 2")
	w.must(w.book.PoolAnswered("three", Passed, "it is gone", satelle))
	if r := roll(); r.Renewal != nil || len(r.Joined) != 1 {
		t.Errorf("after the stop the ledger gives %+v", r)
	}
	calls("four", PoolReplace, "builder-2", "host 3")
	w.must(w.book.PoolAnswered("four", Passed, "builder-2 is gone\nbuilder-2 \n", satelle))
	if r := roll(); r.Renewal == nil || r.Renewal.Failed || r.Renewal.New != "builder-2" || r.Renewal.Worker != "host 3" || r.Renewal.At.IsZero() || len(r.Joined) != 0 {
		t.Errorf("after a replacement the ledger gives %+v", r)
	}
	w.must(w.book.PoolJoined(PoolJoin{"builder-2", "host 4", "builder", "2.3.2"}, satelle))
	w.refused(w.book.PoolReplaced("two", "builder-2", satelle), "no machine is awaited under two")
	w.must(w.book.PoolReplaced("four", "builder-2", satelle))
	w.refused(w.book.PoolReplaced("four", "builder-2", satelle), "no machine is awaited under four")
	if r := roll(); r.Renewal != nil || len(r.Joined) != 1 || r.Joined["host 4"].Release != "2.3.2" {
		t.Errorf("after the new one has joined the ledger gives %+v", r)
	}
	w.must(w.book.PoolJoined(PoolJoin{"builder-2", "host 5", "builder", "2.3.3"}, satelle))
	if r := roll(); len(r.Joined) != 1 || r.Joined["host 5"].Release != "2.3.3" {
		t.Errorf("when another machine has its name the ledger gives %+v", r)
	}
}
