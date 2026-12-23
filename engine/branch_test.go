package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func onBranch(name string) Report {
	return Report{Verdict: Passed, Branch: &Chosen{Name: name, Reason: "a fix for " + name, Default: name == "main"}}
}

func branched(t *testing.T, changes ...string) *world {
	t.Helper()
	return newWorld(t, loaded(t, edited(t, append([]string{"delivery.toml", `skill = "plan"`, "skill = \"plan\"\nbranches = [\"release/*\"]"}, changes...)...)))
}

func (w *world) onBranch(id, branch string) {
	w.t.Helper()
	w.reports["plan"] = []Report{onBranch(branch)}
	w.create(id, Created{Repository: "child"})
	w.settle()
	w.at(id, "approved")
}

func TestAC5ARefusedBranchDoesTheStepAgainWithTheReason(t *testing.T) {
	t.Parallel()
	w := branched(t, "delivery.toml", "pass = \"code\"\nfail = \"plan\"", "pass = \"code\"\nfail = \"blocked\"")
	refused := onBranch("develop")
	refused.Verdict, refused.Reason, refused.Branch.Refused = Failed, "develop is refused", true
	w.reports["plan"] = []Report{refused, onBranch("release/1")}
	w.create("sto_1", Created{Repository: "child"})
	w.settle()
	w.at("sto_1", "approved")
	var plans []Action
	for _, a := range w.seen {
		if a.Skill == "plan" {
			plans = append(plans, a)
		}
	}
	if len(plans) != 2 || !slices.Equal(plans[1].Evidence, []string{"develop is refused"}) || !slices.Equal(plans[1].Branches, []string{"release/*"}) {
		t.Fatalf("%+v", plans)
	}
	if b := w.item("sto_1").Branch; b == nil || *b != (Chosen{Name: "release/1", Reason: "a fix for release/1"}) {
		t.Fatalf("%+v", b)
	}
	w.reports["plan"] = []Report{refused, refused, refused}
	w.create("sto_2", Created{Repository: "child"})
	w.settle()
	w.went("sto_2", "backlog pass plan fail plan fail plan hold blocked")
	if b := w.item("sto_2").Branch; b != nil {
		t.Fatalf("a refused branch is that of the story: %+v", b)
	}
	w.reports["plan"] = []Report{{Verdict: Failed, Reason: "no"}}
	w.create("sto_3", Created{Repository: "child"})
	w.settle()
	w.went("sto_3", "backlog pass plan fail blocked")
}

func TestAC3AStoryKeepsItsBranchUntilAnotherIsChosen(t *testing.T) {
	t.Parallel()
	w := branched(t)
	w.reports["plan"] = []Report{onBranch("release/1"), {Verdict: Passed}, onBranch("main")}
	w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: "again"}, {Verdict: Failed, Reason: "again"}}
	var had []string
	w.loop.Runners[KindCold] = fake(func(ctx context.Context, a Action) Report {
		if a.Gate == "plan-review" {
			name := ""
			w.book.View(func(_ Applied, state State) {
				if b := state.Items[a.Item].Branch; b != nil {
					name = b.Name
				}
			})
			had = append(had, name)
		}
		return w.cold(ctx, a)
	})
	w.create("sto_1", Created{Repository: "child"})
	w.settle()
	if want := []string{"release/1", "release/1", ""}; !slices.Equal(had, want) {
		t.Fatalf("it was on %v and not on %v", had, want)
	}
}

func TestAC6ATaskCarriesStoriesOfOneBranch(t *testing.T) {
	t.Parallel()
	late := []string{"factory.toml", `wait = "15m"`, `wait = "1h"`}
	t.Run("in turn", func(t *testing.T) {
		t.Parallel()
		w := branched(t, late...)
		w.onBranch("sto_1", "main")
		w.pass(time.Minute)
		w.onBranch("sto_2", "release/1")
		w.pass(time.Minute)
		w.onBranch("sto_3", "main")
		w.pass(time.Minute)
		w.onBranch("sto_4", "release/1")
		w.pass(time.Hour)
		w.settle()
		if got := w.tasks(); len(got) != 2 {
			t.Fatalf("the tasks are %v", got)
		}
		for id, want := range map[string]string{"tsk_00000001": "sto_1 sto_3", "tsk_00000002": "sto_2 sto_4"} {
			var made Created
			for _, e := range w.store.events {
				if e.Subject == id && e.Operation == OpCreated {
					w.must(with(e, func(c Created) { made = c }))
				}
			}
			var carried []string
			for _, c := range made.Carries {
				carried = append(carried, c.Item)
			}
			if strings.Join(carried, " ") != want {
				t.Errorf("%s carries %v and not %s", id, carried, want)
			}
		}
		if b := w.item("tsk_00000001").Branch; b != nil {
			t.Errorf("a task of the default branch is on %+v", b)
		}
		if b := w.item("tsk_00000002").Branch; b == nil || b.Name != "release/1" {
			t.Errorf("the task is on %+v", b)
		}
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
			w.at(id, "done")
		}
	})
	t.Run("a branch with too few blocks no other", func(t *testing.T) {
		t.Parallel()
		w := branched(t, append([]string{"factory.toml", "min = 1", "min = 2"}, late...)...)
		w.onBranch("sto_1", "release/1")
		w.onBranch("sto_2", "main")
		if a := w.queued(KindEarly); a.Reason != "queue release holds 1 of branch release/1 and starts with 2; 1 more of another branch wait for a task of their own" {
			t.Fatal(a.Reason)
		}
		w.onBranch("sto_3", "main")
		w.pass(time.Hour)
		w.settle()
		w.at("sto_1", "approved")
		w.at("sto_2", "done")
		w.at("sto_3", "done")
	})
	t.Run("on demand", func(t *testing.T) {
		t.Parallel()
		w := branched(t, late...)
		w.onBranch("sto_1", "release/1")
		w.onBranch("sto_2", "release/2")
		a := w.queued(KindEarly)
		w.must(w.book.Start(a, owner))
		if it := w.item(a.Item); len(it.Carries) != 1 || it.Carries[0].Item != "sto_1" || it.Branch.Name != "release/1" {
			t.Fatalf("%+v", it)
		}
	})
}

func TestAC7CheckRefusesAPatternThatMatchesNoBranchName(t *testing.T) {
	t.Parallel()
	check := func(changes ...string) string {
		_, err := Check(loaded(t, edited(t, changes...)))
		if err == nil {
			return ""
		}
		return err.Error()
	}
	plan := func(pattern string) string {
		return check("delivery.toml", `skill = "plan"`, "skill = \"plan\"\nbranches = [\"main\", '"+pattern+"']")
	}
	for _, pattern := range []string{"", "a..b", "*.lock", "/x", "x/", "a b", "a//b", "-x", ".x", "x/.y", "x.", "@", "HEAD", "a@{b", "a~b", "a^b", "a:b", "a[b", `a\b`, "satelle/*"} {
		if got := plan(pattern); !strings.Contains(got, "workflow delivery, step plan: branches holds ") || !strings.Contains(got, "matches no name that a branch can have") {
			t.Errorf("%q: %q", pattern, got)
		}
	}
	for _, pattern := range []string{"release/*", "**", "**/fix", "v?.x", "develop", "release-1.2", "a@b"} {
		if got := plan(pattern); got != "" {
			t.Errorf("%q: %s", pattern, got)
		}
	}
	set := loaded(t, edited(t, "substrate.toml", "command = \"apply\"", "command = \"apply\"\nbranches = [\"x\"]"))
	set.Applies = &Applies{Workflow: "substrate", By: []string{"owner"}}
	_, err := Check(set)
	for want, got := range map[string]string{
		"only an agent chooses one":      check("delivery.toml", `command = "pr"`, "command = \"pr\"\nbranches = [\"x\"]"),
		"before anything is written":     check("delivery.toml", `skill = "coder"`, "skill = \"coder\"\nbranches = [\"x\"]"),
		"a queue starts this workflow":   check("release.toml", `command = "deploy"`, "command = \"deploy\"\nbranches = [\"x\"]"),
		"this workflow applies commits ": err.Error(),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q does not say %q", got, want)
		}
	}
}

func TestAC5OnlyWhatThePatternsNameIsAllowed(t *testing.T) {
	t.Parallel()
	a := Action{Branches: []string{"release/*", "**"}}
	for name, want := range map[string]bool{"release/1": true, "a/b": true, "satelle/sto_1": false, "a b": false, "-x": false, "": false} {
		if a.Allows(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	if a.Branches = a.Branches[:1]; a.Allows("release/1/x") || a.Allows("develop") {
		t.Error("a branch that no pattern names is allowed")
	}
}
