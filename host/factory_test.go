package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestApplyReadsOnlyWhatIsCommitted(t *testing.T) {
	w := newTrial(t)
	w.edit("workflows/delivery.toml", `start = "backlog"`, `start = "nowhere"`)
	w.apply()
	source, err := w.source()
	must(t, err)
	if head := git(t, w.Root, "rev-parse", "HEAD"); source != head {
		t.Fatalf("the source is %s and not the commit %s", source, head)
	}
	a, err := w.Apply(t.Context(), ann)
	if err != nil || !a.Already {
		t.Fatalf("applying again: %+v %v", a, err)
	}
	git(t, w.Root, "commit", "--quiet", "-am", "Break it")
	_, err = w.Apply(t.Context(), ann)
	holds(t, err, "nowhere")
	if now, _ := w.source(); now != source {
		t.Fatal("what was refused is applied")
	}
}

func TestApplyRefusesWhatIsNotThereAndWhatItDoesNotKnow(t *testing.T) {
	for want, change := range map[string][3]string{
		"satelle.toml: unknown key machine.colour":                                 {"satelle.toml", "items = 2", "items = 2\ncolour = 1"},
		"satelle.toml: name is missing":                                            {"satelle.toml", `name = "trial"`, ""},
		"satelle.toml: machine.items is missing":                                   {"satelle.toml", "items = 2", ""},
		"satelle.toml: repositories.child needs both path and branch":              {"satelle.toml", "branch = \"main\"", ""},
		"agents.toml: unknown key agents.coder.colour":                             {"agents.toml", "[agents.coder]", "[agents.coder]\ncolour = 1"},
		`agents.toml: agents.coder.program is "cat", which Satelle has no adapter`: {"agents.toml", `program = "claude"`, `program = "cat"`},
		"colour":                                 {"workflows/delivery.toml", `start = "backlog"`, "start = \"backlog\"\ncolour = 1"},
		`step pr names script "gone"`:            {"workflows/delivery.toml", `command = "pr"`, `command = "gone"`},
		`step code names script "gone"`:          {"workflows/delivery.toml", `"build", `, `"gone", `},
		`step plan names skill "gone"`:           {"workflows/delivery.toml", `skill = "plan"`, `skill = "gone"`},
		`step plan names agent "gone"`:           {"workflows/delivery.toml", `agent = "planner"`, `agent = "gone"`},
		`gate vet names script "gone"`:           {"workflows/factory.toml", `command = "vet"`, `command = "gone"`},
		`gate vet names script "../agents.toml"`: {"workflows/factory.toml", `command = "vet"`, `command = "../agents.toml"`},
		`gate legal names script "gone"`:         {"workflows/factory.toml", `answer = "legal-answer"`, `answer = "gone"`},
		`gate facts names skill "gone"`:          {"workflows/factory.toml", `review = "fact-check"`, `review = "gone"`},
		`gate facts names agent "gone"`:          {"workflows/factory.toml", "review = \"fact-check\"\nagents = [\"reviewer\"]", "review = \"fact-check\"\nagents = [\"gone\"]"},
	} {
		w := newTrial(t)
		w.edit(change[0], change[1], change[2])
		git(t, w.Root, "commit", "--quiet", "-am", "Break it")
		_, err := w.Apply(t.Context(), ann)
		holds(t, err, want)
		if _, err := w.source(); err == nil {
			t.Fatalf("%s: it was applied all the same", want)
		}
	}
	w := newTrial(t)
	must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts/pr"), 0o644))
	git(t, w.Root, "commit", "--quiet", "-am", "Break it")
	_, err := w.Apply(t.Context(), ann)
	holds(t, err, `script "pr", which is not executable`)
}

func TestAScriptIsReadFromTheCommitOfTheStory(t *testing.T) {
	w := newTrial(t)
	w.apply()
	first, _ := w.source()
	w.edit("scripts/pr", "point pr-before", "echo new")
	git(t, w.Root, "commit", "--quiet", "-am", "Change a script")
	w.apply()
	second, _ := w.source()
	for commit, isNew := range map[string]bool{first: false, second: true} {
		dir, err := w.substrate(t.Context(), commit)
		must(t, err)
		text, err := os.ReadFile(scriptIn(dir, "pr"))
		must(t, err)
		if strings.Contains(string(text), "echo new") != isNew {
			t.Fatalf("commit %s holds the wrong script", commit)
		}
	}
}

func TestTheFactoryIsFoundFromAnyFolderAndWorktreeOfIt(t *testing.T) {
	w := newTrial(t)
	linked := filepath.Join(filepath.Dir(w.Root), "linked")
	git(t, w.Root, "worktree", "add", "--quiet", linked)
	for _, dir := range []string{w.Root, filepath.Join(w.Root, folder, "scripts"), linked} {
		if root, err := Find(dir); err != nil || root != w.Root {
			t.Errorf("from %s it is %s, %v", dir, root, err)
		}
	}
	_, err := Find(w.child)
	holds(t, err, "is not in a factory")
}

func TestTheMachineTakesNoMoreThanItsLimitsAllow(t *testing.T) {
	w := newTrial(t)
	w.edit("agents.toml", "at_once = 2", "at_once = 1")
	w.edit("satelle.toml", "items = 2", "items = 2\n[machine.pressure]\ncpu = 30")
	git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.apply()
	old := pressureDir
	pressureDir = t.TempDir()
	defer func() { pressureDir = old }()
	room := func(id, agent, want string) {
		t.Helper()
		if got := w.room(t.Context(), engine.Action{Item: id, Agent: agent}); got != want {
			t.Errorf("%s: %q and not %q", id, got, want)
		}
	}
	room("sto_1", "", "")
	write(t, filepath.Join(pressureDir, "cpu"), "some avg10=41.50 avg60=1.00 avg300=0.00 total=1\n")
	room("sto_1", "", "this machine is under pressure: cpu is at 42 of the 30 allowed")
	write(t, filepath.Join(pressureDir, "cpu"), "some avg10=4.50 avg60=99.00 avg300=0.00 total=1\n")
	room("sto_1", "", "")
	w.count("sto_1", 1)
	w.count("sto_2", 1)
	room("sto_3", "", "this machine works on 2 of 2 items")
	room("sto_1", "", "")
	w.count("sto_2", -1)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child", Workflow: "article"}, ann))
	due, err := w.Book.Due()
	must(t, err)
	must(t, w.Book.Do(due[0], satelle, worker))
	room("sto_1", "writer", "")
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	git(t, w.Root, "commit", "--quiet", "-am", "Set another limit")
	w.apply()
	room("sto_3", "writer", "agent writer has 1 of 1 sessions open")
	room("sto_3", "reviewer", "")
}
