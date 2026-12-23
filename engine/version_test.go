package engine

import (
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
