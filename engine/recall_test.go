package engine

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const wrongly = "it needs no person"

func (w *world) takesBack(action uint64) {
	w.t.Helper()
	w.must(w.book.Recall(action, wrongly, orchestrator))
}

func (w *world) mayDo(action uint64) (said []string) {
	w.t.Helper()
	for _, do := range []func(*Book) error{
		func(b *Book) error { return b.Reply(action, w.answerTo(action), "I know", orchestrator) },
		func(b *Book) error { return b.Reply(action, w.answerTo(action), "", orchestrator) },
		func(b *Book) error { return b.Withdraw(action, "do it yourself", orchestrator) },
		func(b *Book) error { return b.Release(action, "the account", orchestrator) },
		func(b *Book) error { return b.Release(action, "", orchestrator) },
		func(b *Book) error { return b.Recall(action, wrongly, orchestrator) },
		func(b *Book) error { return b.Reply(action, w.answerTo(action), "", bystander) },
	} {
		if err := do(w.copied()); err != nil {
			said = append(said, err.Error())
		} else {
			said = append(said, "")
		}
	}
	return said
}

func (w *world) answerTo(action uint64) string {
	_, state := w.fold()
	for _, it := range state.Items {
		if it.Call != nil && it.Call.ID == action {
			return it.Call.Answers()[0]
		}
	}
	return ""
}

func timeless(c *OpenCall) OpenCall {
	open := *c
	open.At = time.Time{}
	return open
}

func TestAnActionThatIsTakenBackIsTheOrchestratorsAsBeforeItWasPassedOn(t *testing.T) {
	t.Parallel()
	byStep := func(set *Set, call *Call) *world {
		w := newWorld(t, set)
		w.create("sto_1", Created{})
		w.reports["coder"] = []Report{{Call: call}}
		w.settle()
		return w
	}
	for name, c := range map[string]struct {
		open    func() *world
		answers bool
		waits   bool
	}{
		"a do":     {func() *world { return byStep(firstly(startingAt(t, "code")), toDo()) }, true, false},
		"a decide": {func() *world { return byStep(firstly(startingAt(t, "code")), toDecide()) }, true, false},
		"one that waits for room": {func() *world {
			w := byStep(allowing(firstly(startingAt(t, "code")), 1), toDo())
			w.create("sto_2", Created{})
			w.reports["coder"] = []Report{{Call: toDo()}}
			w.settle()
			w.must(w.book.Release(w.unmarked("sto_2"), "the key", orchestrator))
			return w
		}, true, true},
		"one whose review failed": {func() *world {
			w := newWorld(t, judging(startingAt(t, "code"), 1))
			w.create("sto_1", Created{})
			w.reports["coder"] = []Report{{Call: toDo()}}
			w.judges("judge-do", Failed)
			w.settle()
			w.isFor("sto_1", ForOrchestrator)
			return w
		}, false, false},
		"one of a story that somebody with manage leads": {func() *world {
			w := governedWorld(t, func(set *Set) { set.Actions = &Actions{First: ForOrchestrator} })
			w.must(w.book.Create("sto_1", toProcess("mine"), w.person("ann")))
			_, err := w.book.Ask("sto_1", *toDecide(), w.person("ann"))
			w.must(err)
			return w
		}, false, false},
	} {
		w := c.open()
		before := w.called("sto_1")
		could := w.mayDo(before.ID)
		if (could[0] == "") != c.answers {
			t.Fatalf("%s: the orchestrator may do %q", name, could)
		}
		w.must(w.book.Release(before.ID, "the account", orchestrator))
		if open := w.called("sto_1"); (open.Waits != 0) != c.waits || open.Unmarked() || slices.Equal(w.mayDo(before.ID), could) {
			t.Fatalf("%s: passed on it is %+v", name, open)
		}
		w.must(w.copied().Recall(before.ID, wrongly, keeper))
		w.pass(time.Hour)
		w.takesBack(before.ID)
		after := w.called("sto_1")
		if got, want := timeless(after), timeless(before); !reflect.DeepEqual(got, want) || !after.At.Equal(w.now()) {
			t.Errorf("%s: before it was %+v\nand taken back it is %+v", name, want, got)
		}
		if can := w.mayDo(before.ID); !slices.Equal(can, could) {
			t.Errorf("%s: the orchestrator could do %q\nand can do %q", name, could, can)
		}
		w.isFor("sto_1", before.For)
		w.must(w.book.Release(before.ID, "the signature", orchestrator))
		if mark := w.called("sto_1").Mark; before.First && mark != "the signature" {
			t.Errorf("%s: passed on again it has the mark %q", name, mark)
		}
	}

	w := newWorld(t, allowing(firstly(startingAt(t, "code")), 1))
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, Created{})
		w.reports["coder"] = []Report{{Call: toDo()}}
		w.settle()
		w.must(w.book.Release(w.unmarked(id), "the account", orchestrator))
	}
	if w.called("sto_2").Waits == 0 {
		t.Fatalf("the second has room: %+v", w.called("sto_2"))
	}
	w.takesBack(w.called("sto_1").ID)
	if open := w.called("sto_2"); open.Waits != 0 || open.Mark != "the account" {
		t.Errorf("the room of the one that was taken back is not given to %+v", open)
	}
}

func (w *world) nextOf(id string) (due []string) {
	w.t.Helper()
	all, err := w.book.Due()
	w.must(err)
	for _, a := range all {
		if a.Item == id {
			due = append(due, string(a.Kind)+" "+a.Gate+" "+a.To+" "+a.Reason)
		}
	}
	return due
}

func TestAnActionOfTheOrchestratorEndsWhenItIsTakenBackAndItsItemStandsAsBefore(t *testing.T) {
	t.Parallel()
	at := func(set *Set) *world {
		w := newWorld(t, set)
		w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
		return w
	}
	code := func() *world { return at(firstly(startingAt(t, "code"))) }
	plain := func(*world) {}
	for name, c := range map[string]struct {
		open func() *world
		then func(*world)
	}{
		"it waits for the orchestrator": {code, plain},
		"it was passed on": {code, func(w *world) {
			w.must(w.book.Release(w.called("sto_1").ID, "the account", orchestrator))
		}},
		"it is with the operator at once": {func() *world { return at(manned(startingAt(t, "code"))) }, plain},
		"it is reviewed":                  {func() *world { return at(judging(startingAt(t, "code"), 2)) }, func(w *world) { w.startsGate("sto_1", ReviewGate) }},
		"its review was spoiled": {func() *world { return at(judging(startingAt(t, "code"), 2)) }, func(w *world) {
			r := w.startsGate("sto_1", ReviewGate).Answer(Cannot, "it said nothing")
			r.Again, r.Overran = true, true
			w.must(w.book.Finish(r, satelle))
		}},
		"it waits for room": {func() *world {
			w := at(allowing(startingAt(t, "code"), 1))
			w.create("sto_2", Created{})
			w.asks("sto_2", toDo())
			return w
		}, func(w *world) {
			if w.called("sto_1").Waits == 0 {
				t.Errorf("it has room")
			}
		}},
		"at a parked step": {func() *world {
			w := code()
			w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
			return w
		}, plain},
		"at a step that stopped": {func() *world {
			w := at(firstly(startingAt(t, "plan", "delivery.toml", "fail = \"plan\"\nhold = { rounds = 3, to = \"blocked\" }\n", "")))
			w.passed(w.startsGate("sto_1", ""))
			w.end(w.startsGate("sto_1", "plan-review"), Failed)
			w.does(KindStay, "sto_1")
			return w
		}, plain},
		"with its work done": {func() *world {
			w := code()
			w.passed(w.startsGate("sto_1", ""))
			return w
		}, plain},
		"at a step that stopped and has new words since": {func() *world {
			w := at(firstly(startingAt(t, "plan", "delivery.toml", "fail = \"plan\"\nhold = { rounds = 3, to = \"blocked\" }\n", "")))
			w.passed(w.startsGate("sto_1", ""))
			w.end(w.startsGate("sto_1", "plan-review"), Failed)
			w.does(KindStay, "sto_1")
			return w
		}, func(w *world) {
			w.must(w.book.Reword("sto_1", Created{Title: "clearer"}, owner))
		}},
		"on hold":            {func() *world { w := code(); w.pause("sto_1"); return w }, plain},
		"held while it asks": {code, func(w *world) { w.pause("sto_1"); w.pass(time.Hour); w.unpause("sto_1") }},
	} {
		w := c.open()
		w.pass(time.Minute)
		before, due := w.item("sto_1"), w.nextOf("sto_1")
		w.asks("sto_1", toDecide())
		c.then(w)
		w.pass(100 * time.Hour)
		w.takesBack(w.called("sto_1").ID)
		after := w.item("sto_1")
		if name == "at a step that stopped and has new words since" {
			if after.Step != before.Step || after.Call != nil || after.Stay != "" || !after.Began.IsZero() || !after.Since.Equal(w.now()) {
				t.Errorf("%s: it is %+v", name, after)
			}
			continue
		}
		for what, of := range map[string][2]any{
			"the step":     {before.Step, after.Step},
			"the visit":    {before.Visit, after.Visit},
			"the work":     {before.Work, after.Work},
			"the stay":     {before.Stay, after.Stay},
			"stayed":       {before.Stayed, after.Stayed},
			"a lost try":   {len(before.Spoiled), len(after.Spoiled)},
			"the results":  {before.Results, after.Results},
			"the hold":     {before.Paused, after.Paused},
			"the answers":  {before.Given, after.Given},
			"the answer":   {before.Replied, after.Replied},
			"what is due":  {due, w.nextOf("sto_1")},
			"the question": {(*OpenCall)(nil), after.Call},
		} {
			if !reflect.DeepEqual(of[0], of[1]) {
				t.Errorf("%s: %s was %+v\nand is %+v\n%s", name, what, of[0], of[1], w.history("sto_1"))
			}
		}
		w.asks("sto_1", toDo())
	}
}

func TestATimeInWhichTheOrchestratorAskedCountsAgainstNoLimitOnceItIsTakenBack(t *testing.T) {
	t.Parallel()
	for name, asks := range map[string]func(*world){
		"a question": func(w *world) {
			w.asks("sto_1", toDo())
			w.pass(9 * time.Hour)
			w.takesBack(w.called("sto_1").ID)
		},
		"a question before a hold that is longer": func(w *world) {
			w.asks("sto_1", toDo())
			w.pass(time.Hour)
			w.pause("sto_1")
			w.pass(9 * time.Hour)
			w.takesBack(w.called("sto_1").ID)
			w.pass(time.Hour)
			w.unpause("sto_1")
		},
		"a question in a hold that is shorter": func(w *world) {
			w.pause("sto_1")
			w.pass(time.Hour)
			w.asks("sto_1", toDo())
			w.pass(time.Hour)
			w.unpause("sto_1")
			w.pass(9 * time.Hour)
			w.takesBack(w.called("sto_1").ID)
		},
		"a question in a hold": func(w *world) {
			w.pause("sto_1")
			w.pass(time.Hour)
			w.asks("sto_1", toDo())
			w.pass(time.Hour)
			w.takesBack(w.called("sto_1").ID)
			w.pass(time.Hour)
			w.unpause("sto_1")
		},
	} {
		w := newWorld(t, manned(startingAt(t, "code", "delivery.toml", "agent = \"coder\"\n", "agent = \"coder\"\nlimit = \"1h\"\n")))
		w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
		w.passed(w.startsGate("sto_1", ""))
		w.pass(10 * time.Minute)
		asks(w)
		over := func() bool {
			return slices.ContainsFunc(w.nextOf("sto_1"), func(a string) bool { return strings.HasPrefix(a, string(KindMove)) })
		}
		if w.pass(49 * time.Minute); over() {
			t.Errorf("%s uses up the limit of the step: %q\n%s", name, w.nextOf("sto_1"), w.history("sto_1"))
		}
		if w.pass(2 * time.Minute); !over() {
			t.Errorf("after %s the step has more than its limit: %q\n%s", name, w.nextOf("sto_1"), w.history("sto_1"))
		}
	}
}

func TestWhatTheOrchestratorMayNotTakeBackIsRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	byStep := func(set *Set, call *Call) *world {
		w := newWorld(t, set)
		w.create("sto_1", Created{})
		w.reports["coder"] = []Report{{Call: call}}
		w.settle()
		return w
	}
	first := func(call *Call) *world { return byStep(firstly(startingAt(t, "code")), call) }
	plain := func(call *Call) *world { return byStep(manned(startingAt(t, "code")), call) }
	id := func(w *world) uint64 { return w.called("sto_1").ID }
	const permission, ended = "asks for a permission, and only a person gives one", ": it has ended"
	for name, c := range map[string]struct {
		open func() (*world, uint64)
		want string
	}{
		"a permission for a step": {func() (*world, uint64) { w := plain(toAllow()); return w, id(w) }, permission},
		"a permission that it let through": {func() (*world, uint64) {
			w := first(toAllow())
			w.must(w.book.Release(id(w), "it cannot go on", orchestrator))
			return w, id(w)
		}, permission},
		"a permission that it asked for": {func() (*world, uint64) {
			w, _ := atCode(t)
			w.asks("sto_1", toAllow())
			return w, id(w)
		}, permission},
		"one that a person passed on": {func() (*world, uint64) {
			w := first(toDo())
			w.must(w.book.Release(id(w), "the account", keeper))
			return w, id(w)
		}, "was passed on by ann, who is a person"},
		"its own that a person passed on": {func() (*world, uint64) {
			w := newWorld(t, firstly(startingAt(t, "code")))
			w.create("sto_1", Created{})
			w.asks("sto_1", toDo())
			w.must(w.book.Release(id(w), "the account", keeper))
			return w, id(w)
		}, "was passed on by ann, who is a person"},
		"one that came by itself": {func() (*world, uint64) { w := plain(toDo()); return w, id(w) }, "was neither asked nor passed on by the orchestrator"},
		"one that it still has":   {func() (*world, uint64) { w := first(toDo()); return w, id(w) }, "was neither asked nor passed on by the orchestrator"},
		"one that a person asked": {func() (*world, uint64) {
			w, _ := atCode(t)
			_, err := w.book.Ask("sto_1", *toDo(), keeper)
			w.must(err)
			return w, id(w)
		}, "was neither asked nor passed on by the orchestrator"},
		"one that was answered": {func() (*world, uint64) {
			w := plain(toDecide())
			action := id(w)
			w.replies("sto_1", "2", "")
			return w, action
		}, "ann answered it first, with 2: the blue one"},
		"one that was answered after it was passed on": {func() (*world, uint64) {
			w := first(toDecide())
			action := id(w)
			w.must(w.book.Release(action, "the account", orchestrator))
			w.replies("sto_1", "2", "")
			return w, action
		}, "ann answered it first, with 2: the blue one"},
		"one that was withdrawn": {func() (*world, uint64) {
			w := newWorld(t, judging(startingAt(t, "code"), 1))
			w.create("sto_1", Created{})
			w.reports["coder"] = []Report{{Call: toDo()}}
			w.judges("judge-do", Failed)
			w.settle()
			action := id(w)
			w.must(w.book.Withdraw(action, "do it yourself", orchestrator))
			return w, action
		}, ended},
		"one whose item was moved": {func() (*world, uint64) {
			w := first(toDo())
			action := id(w)
			w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
			return w, action
		}, ended},
		"one that was taken back before": {func() (*world, uint64) {
			w, _ := atCode(t)
			w.asks("sto_1", toDo())
			action := id(w)
			w.takesBack(action)
			return w, action
		}, ended},
		"one that never was": {func() (*world, uint64) { w, _ := atCode(t); return w, 999 }, "there is no open action 999"},
	} {
		w, action := c.open()
		had := len(w.store.events)
		for _, by := range []Actor{orchestrator, keeper} {
			if err := w.book.Recall(action, wrongly, by); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v, want %q", name, err, c.want)
			}
		}
		if len(w.store.events) != had {
			t.Errorf("%s was refused, and is in the ledger\n%s", name, w.history("sto_1"))
		}
	}

	w := first(toDo())
	w.must(w.book.Release(id(w), "the account", orchestrator))
	w.refused(w.book.Recall(id(w), " ", orchestrator), "with a reason")
	w.refused(w.book.Recall(id(w), wrongly, Actor{Name: "agent", Kind: ledger.KindAgent}), "agent is neither")
	w.takesBack(id(w))
}
