package engine

import (
	"slices"
	"testing"
)

func TestWhoeverWorkedWhenTheRevisionChangedIsItsAuthorWhateverBecameOfTheAttempt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	planner := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.begin(planner, satelle, "host-2", Author{"s-1", "third"}))
	same := w.item("sto_1").Revision
	done := planner.Answer(Passed, "")
	done.After = &same
	w.must(w.book.Finish(done, satelle))
	w.settleTo("sto_1", KindAgent)
	coder := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.begin(coder, satelle, "host-2", Author{"s-2", "second"}))
	if it := w.item("sto_1"); len(it.Families) != 0 || len(it.Authors) != 1 {
		t.Fatalf("before anything changed the authors are %v, and %v may be", it.Families, it.Authors)
	}
	w.must(w.book.Lapse("sto_1", "host-2", "it was killed", satelle))
	w.must(w.book.Revise("sto_1", Revision{ID: "another"}, satelle))
	if it := w.item("sto_1"); !slices.Equal(it.Families, []string{"second"}) || !slices.Contains(it.Sessions, "s-2") || len(it.Authors) != 0 {
		t.Fatalf("the authors are %v in the sessions %v", it.Families, it.Sessions)
	}
}

func TestTheLoopRecordsTheAuthorWhenTheWorkStarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.loop.Author = func(a Action) Author { return Author{"session of " + a.Agent, "family of " + a.Agent} }
	w.until("sto_1", "done")
	told := 0
	for _, a := range w.seen {
		if a.Kind == KindAgent && a.Session == "session of "+a.Agent && a.Family == "family of "+a.Agent {
			told++
		}
	}
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Operation == OpStarted {
			w.must(with(e, func(a Action) {
				if a.Kind == KindAgent && a.Family == "family of "+a.Agent {
					told--
				}
			}))
		}
	}
	if it := w.item("sto_1"); told != 0 || !slices.Contains(it.Families, "family of coder") || slices.Contains(it.Families, "family of planner") {
		t.Fatalf("%d, and the authors are %v", told, it.Families)
	}
}
