package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestWhoeverWorkedWhenTheRevisionChangedIsItsAuthorWhateverBecameOfTheAttempt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	planner := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.begin(planner, satelle, "host-2", Author{Session: "s-1", Family: "third"}))
	same := w.item("sto_1").Revision
	done := planner.Answer(Passed, "")
	done.After = &same
	w.must(w.book.Finish(done, satelle))
	w.settleTo("sto_1", KindAgent)
	coder := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.begin(coder, satelle, "host-2", Author{Session: "s-2", Family: "second"}))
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
	w.loop.Author = func(a Action) (Author, error) {
		return Author{Session: "session of " + a.Agent, Family: "family of " + a.Agent}, nil
	}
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

func TestNoWorkIsStartedWhileItsAuthorCannotBeRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	broken := true
	w.loop.Author = func(a Action) (Author, error) {
		if broken {
			return Author{Session: "s-1"}, errors.New("the agents are broken")
		}
		return Author{Session: "s-2", Family: "family of " + a.Agent}, nil
	}
	started := func() (families []string) {
		events, _ := w.store.Read(0)
		for _, e := range events {
			if e.Operation == OpStarted {
				w.must(with(e, func(a Action) {
					if a.Kind == KindAgent {
						families = append(families, a.Family)
					}
				}))
			}
		}
		return families
	}
	w.must(w.loop.Settle(t.Context()))
	if got := started(); len(got) != 0 {
		t.Fatalf("work was started by the families %q", got)
	}
	if !slices.ContainsFunc(w.told, func(s string) bool {
		return strings.Contains(s, "sto_1") && strings.Contains(s, "the agents are broken")
	}) {
		t.Fatalf("the reason is not shown: %q", w.told)
	}
	broken = false
	w.until("sto_1", "done")
	if got := started(); len(got) == 0 || slices.Contains(got, "") {
		t.Fatalf("work was started by the families %q", got)
	}
}

func TestAC5TheLedgerRecordsTheLevelAndTheModelThatRan(t *testing.T) {
	t.Parallel()
	step := ""
	for _, c := range []struct{ level, ran string }{{"high", "claude-opus-5-6"}, {"", ""}} {
		w := newWorld(t, loaded(t, factoryDir))
		w.create("sto_1", Created{})
		w.settleTo("sto_1", KindAgent)
		work := w.due(KindAgent, "sto_1")[0]
		w.must(w.book.begin(work, satelle, "host-1", Author{Session: "s-1", Model: "opus", Effort: c.level}))
		same := w.item("sto_1").Revision
		done := work.Answer(Passed, "")
		done.After, done.Model, done.Effort, done.Ran = &same, "opus", c.level, c.ran
		w.must(w.book.Finish(done, satelle))
		events, err := w.store.Read(0)
		w.must(err)
		started, finished := false, false
		for _, e := range events {
			switch e.Operation {
			case OpStarted:
				w.must(with(e, func(a Action) { started = started || a.Model == "opus" && a.Effort == c.level }))
			case OpFinished:
				w.must(with(e, func(r Result) { finished = finished || r.Model == "opus" && r.Effort == c.level && r.Ran == c.ran }))
			}
			if c.level == "" && (strings.Contains(e.Evidence, `"Effort"`) || strings.Contains(e.Evidence, `"Ran"`)) {
				t.Errorf("a record without a level holds one: %s", e.Evidence)
			}
		}
		if !started || !finished {
			t.Errorf("%+v: the start is recorded %t, and the end %t", c, started, finished)
		}
		_, state, err := Fold(events)
		w.must(err)
		w.settle()
		if step += " " + state.Items["sto_1"].Step + " " + w.item("sto_1").Step; c.level == "" && step[:len(step)/2] != step[len(step)/2:] {
			t.Errorf("records without a level are read otherwise: %s", step)
		}
	}
}
