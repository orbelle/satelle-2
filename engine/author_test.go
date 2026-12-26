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
	w.loop.Names = func(worker string) string { return "nuc of " + worker }
	w.until("sto_1", "done")
	told, named := 0, map[Kind]int{}
	for _, a := range w.seen {
		if a.Kind == KindAgent && a.Session == "session of "+a.Agent && a.Family == "family of "+a.Agent {
			told++
		}
	}
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Operation == OpStarted {
			w.must(with(e, func(a Action) {
				if a.Works() {
					if named[a.Kind]++; a.Worker != "host-1" || a.Machine != "nuc of host-1" {
						t.Errorf("the start of %s on %s records the machine %q", a.Kind, a.Worker, a.Machine)
					}
				}
				if a.Kind == KindAgent && a.Family == "family of "+a.Agent {
					told--
				}
			}))
		}
	}
	if named[KindAgent] == 0 || named[KindCommand] == 0 {
		t.Errorf("no start of an agent and of a command is recorded: %v", named)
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

func TestAMoveToTheBaseIsNobodysWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	base := Revision{ID: "base", Base: "base"}
	works := func(id, session, family string) Action {
		t.Helper()
		a := w.due(KindAgent, id)[0]
		w.must(w.book.begin(a, satelle, "host-2", Author{Session: session, Family: family}))
		return a
	}
	ends := func(a Action, after Revision, family string) {
		t.Helper()
		r := a.Answer(Passed, "")
		r.After, r.Family = &after, family
		w.must(w.book.Finish(r, satelle))
	}
	lapsed := func(id string) {
		t.Helper()
		w.settleTo(id, KindAgent)
		ends(works(id, "s-1 "+id, "third"), base, "third")
		if it := w.item(id); len(it.Families) != 0 {
			t.Fatalf("the planner is an author: %v", it.Families)
		}
		w.settleTo(id, KindAgent)
		works(id, "s-2 "+id, "second")
		w.must(w.book.Lapse(id, "host-2", "it was killed", satelle))
		w.must(w.book.Revise(id, base, satelle))
		if it := w.item(id); len(it.Families) != 0 || len(it.Authors) != 1 {
			t.Fatalf("after the move the authors are %v, and %v may be", it.Families, it.Authors)
		}
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
	}
	lapsed("sto_1")
	ends(works("sto_1", "s-3", "fourth"), Revision{ID: "work", Base: "base"}, "fourth")
	if it := w.item("sto_1"); !slices.Equal(it.Families, []string{"fourth", "second"}) || !slices.Contains(it.Sessions, "s-2 sto_1") {
		t.Errorf("the authors are %v in the sessions %v", it.Families, it.Sessions)
	}
	lapsed("sto_2")
	ends(works("sto_2", "s-4", "fourth"), Revision{ID: "newer", Base: "newer"}, "fourth")
	w.must(w.book.Revise("sto_2", Revision{ID: "work", Base: "newer"}, satelle))
	if it := w.item("sto_2"); len(it.Families) != 0 {
		t.Errorf("work that left nothing has the authors %v", it.Families)
	}
	lapsed("sto_3")
	r := works("sto_3", "s-5", "fourth").Answer(Cannot, "")
	r.After, r.Limit = &Revision{ID: "newer", Base: "newer"}, &Limit{}
	w.must(w.book.limited(r, satelle))
	if it := w.item("sto_3"); it.Revision.ID != "newer" || len(it.Families) != 0 || len(it.Authors) != 1 || it.Authors[0].Family != "second" {
		t.Errorf("at its limit after the move: %+v by %v, and %v may be", it.Revision, it.Families, it.Authors)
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

func TestTheMachineThatTakesTheWorkDecidesWhoIsRecordedAsItsAuthor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.loop.Author = func(a Action) (Author, error) {
		return Author{Session: "session of " + a.Agent, Agent: a.Agent, Family: "family of " + a.Agent}, nil
	}
	w.loop.Take = func(Action) (string, []string) { return "host-2", nil }
	away := true
	w.loop.At = func(a Action, worker string, who Author) (Author, error) {
		if a.Agent != "coder" {
			return who, nil
		}
		if away {
			return who, errors.New("nobody is signed in on " + worker)
		}
		return Author{Session: who.Session, Agent: "spare", Family: "family of spare", For: a.Agent, Reason: "not signed in on " + worker}, nil
	}
	started := func() (all []Action) {
		events, _ := w.store.Read(0)
		for _, e := range events {
			if e.Operation == OpStarted {
				w.must(with(e, func(a Action) {
					if a.Kind == KindAgent && (a.Agent == "coder" || a.For == "coder") {
						all = append(all, a)
					}
				}))
			}
		}
		return all
	}
	w.must(w.loop.Settle(t.Context()))
	if got := started(); len(got) != 0 {
		t.Fatalf("the work was started: %+v", got)
	}
	if !slices.ContainsFunc(w.told, func(s string) bool { return strings.Contains(s, "nobody is signed in on host-2") }) {
		t.Errorf("the reason is not shown: %q", w.told)
	}
	away = false
	w.until("sto_1", "done")
	got := started()
	if len(got) == 0 {
		t.Fatal("the work was never started")
	}
	for _, a := range got {
		if a.Agent != "spare" || a.Family != "family of spare" || a.For != "coder" || a.Reason != "not signed in on host-2" || a.Worker != "host-2" {
			t.Errorf("the ledger has %+v", a)
		}
	}
	if !slices.ContainsFunc(w.seen, func(a Action) bool { return a.Agent == "spare" && a.Family == "family of spare" }) ||
		slices.ContainsFunc(w.seen, func(a Action) bool { return a.Agent == "coder" }) {
		t.Error("the work was not given to the one that the ledger names")
	}
}
