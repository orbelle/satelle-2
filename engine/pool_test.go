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
	w := newWorld(t, far())
	stop := func(id string) error {
		return w.book.CallsPool(PoolCall{ID: id, Act: PoolStop, Machine: "builder-1", Worker: "host 2"}, satelle)
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Create(id, Created{Title: id, Revision: Revision{ID: "r"}}, owner))
	}
	w.must(w.book.Do(w.starting("sto_1", ""), satelle, "host 2"))
	w.refused(stop("one"), "builder-1 is not stopped: it works on sto_1")
	w.must(w.book.Finish(w.item("sto_1").Open[""].Answer(Passed, "good"), satelle))
	w.must(stop("one"))
	next := w.starting("sto_2", "")
	w.refused(w.book.Do(next, satelle, "host 2"), "builder-1 is being stopped")
	w.must(w.book.begins(next, satelle, "host 2", Author{}, true))
	w.must(w.book.Finish(w.item("sto_2").Open[""].Answer(Failed, "again"), satelle))
	w.must(w.book.PoolAnswered("one", Cannot, "it stays", satelle))
	w.must(w.book.Create("sto_3", Created{Title: "three", Revision: Revision{ID: "r"}}, owner))
	w.must(w.book.Do(w.starting("sto_3", ""), satelle, "host 2"))
}
