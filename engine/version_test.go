package engine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func smallFlow(t *testing.T, source, steps string) *Set {
	t.Helper()
	dir := t.TempDir()
	text := "name = \"small\"\n" + steps + "\n[steps.done]\nend = true\n" +
		"[gates.legal]\nask = \"legal-ask\"\nanswer = \"legal-answer\"\n[depends]\ntag = \"after\"\nmet_by = [\"done\"]\n[workflows]\ndefault = \"small\"\n"
	if err := os.WriteFile(filepath.Join(dir, "small.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loaded(t, dir)
	set.Source = source
	return set
}

func (w *world) applies(set *Set) {
	w.t.Helper()
	_, err := w.book.Apply(set, owner)
	w.must(err)
}

func (w *world) startedOn(id string) (starts []string) {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == id && e.Operation == OpStarted {
			w.must(with(e, func(a Action) {
				starts = append(starts, strings.Join(strings.Fields(a.Step+" "+a.Gate+" "+a.Source), " "))
			}))
		}
	}
	return starts
}

func (w *world) begins(id string, want ...string) {
	w.t.Helper()
	if got := w.startedOn(id); !slices.Equal(got, want) {
		w.t.Fatalf("%s started %q and not %q\n%s", id, got, want, w.history(id))
	}
}

func (w *world) adoptions(id string) (n int) {
	for _, e := range w.store.events {
		if e.Subject == id && e.Operation == OpAdopted {
			n++
		}
	}
	return n
}

func TestFirstWorkTakesTheVersionInForceAndLaterWorkKeepsIt(t *testing.T) {
	t.Parallel()
	for workflow, want := range map[string]struct {
		step   string
		starts []string
	}{
		"article": {"draft", []string{"draft bbb", "draft facts bbb", "sign-off editor bbb", "sign-off legal bbb", "publish bbb"}},
		"delivery": {"plan", []string{"backlog story-shape aaa", "plan bbb", "plan plan-review bbb", "code bbb", "code scope bbb", "code vet bbb",
			"unit-tests unit bbb", "pr bbb", "approval review bbb"}},
	} {
		t.Run(workflow, func(t *testing.T) {
			t.Parallel()
			first, second := onTrial(t, "aaa"), onTrial(t, "bbb")
			w := newWorld(t, first)
			w.create("sto_1", Created{Workflow: workflow})
			w.applies(second)
			w.settle()
			w.applies(onTrial(t, "ccc"))
			if open, asked := w.item("sto_1").Open["editor#0"]; asked {
				w.must(w.book.Finish(open.Answer(Passed, ""), owner))
				w.answer("sto_1", "yes")
			}
			w.until("sto_1", "done")
			w.begins("sto_1", want.starts...)
			by, a := w.last("sto_1", OpAdopted)
			if w.adoptions("sto_1") != 1 || by != satelle.Name || a.Step != want.step || a.To != want.step ||
				a.Version != first.Version() || a.Onto != second.Version() || a.Source != "aaa" || a.Commit != "bbb" {
				t.Errorf("%s made this change: %+v\n%s", by, a, w.history("sto_1"))
			}
			if got := w.item("sto_1").Version; got != second.Version() {
				t.Errorf("it ended on %s", got)
			}
		})
	}
}

func TestACheckAtTheFirstStepDoesNotBindTheItem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		steps string
		goOn  func(*world)
		want  []string
	}{
		"a need that asks outside": {
			"start = \"first\"\n[steps.first]\nneeds = [\"legal\"]\ncommand = \"vet\"\npass = \"done\"\n",
			func(w *world) { w.answer("sto_1", "yes") },
			[]string{"first legal aaa", "first bbb"},
		},
		"the work of a step before the one where stories wait": {
			"start = \"inbox\"\nwaits = \"backlog\"\n[steps.inbox]\nagent = \"coder\"\nskill = \"sort\"\n[steps.backlog]\ncommand = \"vet\"\npass = \"done\"\n[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\n",
			func(w *world) { w.must(w.book.Move("sto_1", "backlog", "", "agreed", owner)) },
			[]string{"inbox aaa", "backlog bbb"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, smallFlow(t, "aaa", c.steps))
			w.create("sto_1", Created{})
			w.settle()
			w.begins("sto_1", c.want[0])
			w.applies(smallFlow(t, "bbb", c.steps))
			c.goOn(w)
			w.until("sto_1", "done")
			w.begins("sto_1", c.want...)
		})
	}
}

func TestOnlyAnItemWhoseStepIsGoneBeginsOnItsOwnVersion(t *testing.T) {
	t.Parallel()
	renamed := []string{"article.toml", `start = "draft"`, `start = "outline"`, "article.toml", "[steps.draft]", "[steps.outline]",
		"article.toml", `fail = "draft"`, `fail = "outline"`}
	for name, changes := range map[string][]string{
		"the step is gone":    append(slices.Clone(renamed), "article.toml", `fail = "draft"`, `fail = "outline"`),
		"the step only parks": append(slices.Clone(renamed), "article.toml", "[steps.dropped]", "[steps.draft]\npark = true\n\n[steps.dropped]"),
		"the step is an end":  append(slices.Clone(renamed), "article.toml", "[steps.dropped]", "[steps.draft]\nend = true\n\n[steps.dropped]"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, onTrial(t, "aaa"))
			w.create("art_1", Created{Workflow: "article"})
			w.create("sto_1", Created{})
			w.applies(onTrial(t, "bbb", changes...))
			w.settle()
			w.begins("art_1", "draft aaa", "draft facts aaa", "sign-off editor aaa")
			if w.adoptions("art_1") != 0 {
				t.Error("it changed its version")
			}
			if starts := w.startedOn("sto_1"); len(starts) < 2 || starts[1] != "plan bbb" {
				t.Errorf("the other item started %q", starts)
			}
		})
	}
}

func TestATrialBeginsOnItsOwnCommitWhileAStoryTakesTheOneInForce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "code"))
	w.try("sto_1", onTrial(t, "bbb"), Created{})
	w.create("sto_2", Created{})
	w.applies(allows(loaded(t, factoryDir), "ccc", "code"))
	w.settle()
	w.begins("sto_1", "backlog story-shape bbb", "plan bbb", "plan plan-review bbb", "code bbb", "code scope bbb", "code vet bbb")
	if w.adoptions("sto_1") != 0 {
		t.Error("the trial changed its version")
	}
	if starts := w.startedOn("sto_2"); len(starts) < 2 || starts[1] != "plan ccc" {
		t.Errorf("the story started %q", starts)
	}
}

func TestAStoryKeepsItsPlaceInTheLineWhenItTakesTheVersionInForce(t *testing.T) {
	t.Parallel()
	steps := "start = \"first\"\n[steps.first]\ncommand = \"vet\"\npass = \"done\"\n"
	w := newWorld(t, smallFlow(t, "aaa", steps))
	only := ""
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item == only, false })
	w.create("sto_before", Created{})
	w.create("sto_old", Created{Tags: []string{"after:sto_before"}})
	w.settle()
	w.pass(time.Minute)
	w.applies(smallFlow(t, "bbb", steps))
	w.create("sto_young", Created{})
	w.settle()
	w.pass(time.Minute)
	only = "sto_before"
	w.settle()
	w.at("sto_before", "done")
	due, err := w.book.Due()
	w.must(err)
	var line []string
	for _, a := range due {
		line = append(line, a.Item+" "+a.Source)
	}
	if want := []string{"sto_old bbb", "sto_young bbb"}; !slices.Equal(line, want) {
		t.Fatalf("the line is %q and not %q", line, want)
	}
}

func TestAStoryBroughtBackFromItsEndTakesTheVersionInForce(t *testing.T) {
	t.Parallel()
	steps := "start = \"first\"\n[steps.first]\ncommand = \"vet\"\npass = \"done\"\n[[route]]\nfrom = [\"done\"]\nto = \"first\"\n"
	w := newWorld(t, smallFlow(t, "aaa", steps))
	w.create("sto_1", Created{})
	w.until("sto_1", "done")
	w.must(w.book.Move("sto_1", "first", "", "once more", owner))
	w.applies(smallFlow(t, "bbb", steps))
	w.until("sto_1", "done")
	w.begins("sto_1", "first aaa", "first bbb")
}

func TestTheFirstWorkOnAStoryIsKeptUntilItIsReopened(t *testing.T) {
	t.Parallel()
	w := newWorld(t, smallFlow(t, "aaa", "start = \"inbox\"\nwaits = \"backlog\"\n[steps.inbox]\nagent = \"coder\"\nskill = \"sort\"\n[steps.backlog]\nneeds = [\"legal\"]\npass = \"first\"\n"+
		"[steps.first]\ncommand = \"vet\"\npass = \"second\"\n[steps.second]\nneeds = [\"legal\"]\ncommand = \"test\"\npass = \"done\"\n"+
		"[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\n[[route]]\nfrom = [\"done\"]\nto = \"first\"\n"))
	first := func(when string, want time.Time) {
		t.Helper()
		if got := w.item("sto_1").First; !got.Equal(want) {
			t.Fatalf("%s the first work was at %s and not at %s\n%s", when, got, want, w.history("sto_1"))
		}
	}
	w.create("sto_1", Created{})
	w.settle()
	w.pass(time.Hour)
	w.must(w.book.Move("sto_1", "backlog", "", "agreed", owner))
	w.settle()
	first("before the work", time.Time{})
	w.pass(time.Hour)
	began := w.now()
	w.answer("sto_1", "yes")
	w.settle()
	first("after a step", began)
	w.pass(time.Hour)
	w.answer("sto_1", "yes")
	w.until("sto_1", "done")
	first("at the end", began)
	w.pass(time.Hour)
	w.must(w.book.Move("sto_1", "first", "", "once more", owner))
	first("once it is open again", time.Time{})
	again := w.now()
	w.settle()
	first("with new work", again)
}

func waitsBy(t *testing.T, source, tag string, metBy ...string) *Set {
	t.Helper()
	set := smallFlow(t, source, "start = \"first\"\n[steps.first]\ncommand = \"vet\"\npass = \"second\"\n"+
		"[steps.second]\ncommand = \"test\"\npass = \"done\"\nfail = \"first\"\n[steps.gone]\nend = true\n[[route]]\nfrom = [\"*\"]\nto = \"gone\"\n")
	set.Depends.Tag, set.Depends.MetBy = tag, metBy
	return allows(set, source, "second")
}

func (w *world) ahead(id string, want ...string) {
	w.t.Helper()
	applied, state := w.fold()
	if _, on := Ahead(applied, state, w.now(), id); !slices.Equal(on, want) {
		w.t.Fatalf("%s has %q ahead and not %q", id, on, want)
	}
}

func (w *world) counts(ready, dependent int) {
	w.t.Helper()
	applied, state := w.fold()
	if n := WhatNext(applied, state, w.now()); n.Ready != ready || n.Dependent != dependent {
		w.t.Fatalf("%d are ready and %d wait, not %d and %d", n.Ready, n.Dependent, ready, dependent)
	}
}

func TestAStoryStopsWaitingWhenTheVersionInForceCountsTheEndThatCame(t *testing.T) {
	t.Parallel()
	const waits = "waits for sto_1, which is at gone"
	w := newWorld(t, waitsBy(t, "aaa", "after", "done"))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "gone", "", "not needed", owner))
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.create("sto_3", Created{Tags: []string{"after:sto_2"}})
	w.try("sto_tried", waitsBy(t, "ccc", "after", "done"), Created{Tags: []string{"after:sto_1"}})
	w.settle()
	w.waits("sto_2", waits)
	w.waits("sto_tried", waits)
	w.ahead("sto_2", "sto_1")
	applied, state := w.fold()
	before := WhatNext(applied, state, w.now())

	w.applies(waitsBy(t, "bbb", "after", "done", "gone"))
	w.ahead("sto_2")
	w.ahead("sto_tried", "sto_1")
	w.counts(before.Ready+1, before.Dependent-1)
	w.until("sto_2", "done")
	w.begins("sto_2", "first bbb", "second bbb")
	w.went("sto_2", "first pass second pass done")
	if n := w.adoptions("sto_2"); n != 1 {
		t.Errorf("it changed its version %d times", n)
	}
	w.at("sto_3", "done")
	w.waits("sto_tried", waits)
	w.begins("sto_tried")
}

func TestAStoryThatHasBegunKeepsItsWaitWhileOneThatHasNotTakesTheOneInForce(t *testing.T) {
	t.Parallel()
	const waits = "waits for sto_1, which is at gone"
	w := newWorld(t, waitsBy(t, "aaa", "after", "done", "gone"))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "gone", "", "not needed", owner))
	places := 1
	w.loop.Take = w.takes(func(a Action) (bool, bool) {
		if a.Item != "sto_begun" || places == 0 {
			return false, false
		}
		places--
		return true, false
	})
	after := Created{Tags: []string{"after:sto_1"}}
	w.create("sto_begun", after)
	w.create("sto_late", after)
	w.try("sto_tried", waitsBy(t, "ccc", "after", "done", "gone"), after)
	w.settle()
	w.begins("sto_begun", "first aaa")

	w.applies(waitsBy(t, "bbb", "after", "done"))
	w.waits("sto_late", waits)
	w.exits("test", 1)
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item != "sto_tried", false })
	w.until("sto_begun", "done")
	w.begins("sto_begun", "first aaa", "second aaa", "first aaa", "second aaa")
	w.loop.Take = nil
	w.settle()
	w.begins("sto_tried", "first ccc", "second ccc")
	w.waits("sto_late", waits)
	w.begins("sto_late")
	if w.adoptions("sto_late") != 0 {
		t.Error("the story that waits changed its version")
	}
}

func TestTheTagOfTheVersionInForceSaysWhoWaitsAndWhatIsHeldBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t, waitsBy(t, "aaa", "after", "done"))
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, false })
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Tags: []string{"needs:sto_1"}})
	w.create("sto_3", Created{Tags: []string{"after:sto_1"}})
	w.create("sto_4", Created{Tags: []string{"needs:sto_2"}})
	w.settle()
	w.applies(waitsBy(t, "bbb", "needs", "done"))
	w.waits("sto_2", "waits for sto_1, which is at first")
	w.ahead("sto_2", "sto_1")
	w.ahead("sto_3")
	w.counts(2, 2)
	applied, state := w.fold()
	if got, want := HoldsBack(applied, state), map[string]int{"sto_1": 2, "sto_2": 1}; !maps.Equal(got, want) {
		t.Errorf("held back: %v and not %v", got, want)
	}
}
