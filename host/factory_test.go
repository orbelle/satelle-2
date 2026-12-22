package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestAC3ApplyRecordsThePeopleAlsoForTheSameCommit(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.edit("satelle.toml", "items = 2", "items = 2\n[people]\nann = [\"owner\"]\nbo = []")
	git(t, w.Root, "commit", "--quiet", "-am", "Name the people")
	set, _, err := w.load(t.Context(), git(t, w.Root, "rev-parse", "HEAD"))
	must(t, err)
	set.People = nil
	_, err = w.Book.Apply(set, ann)
	must(t, err)
	for _, already := range []bool{false, true} {
		a, err := w.Apply(t.Context(), ann)
		if err != nil || a.Already != already {
			t.Errorf("AC3: %+v %v", a, err)
		}
		w.Book.View(func(applied engine.Applied, _ engine.State) {
			by, named := applied.Person("ann")
			_, other := applied.Person("bo")
			if _, eve := applied.Person("eve"); !named || !other || eve || !slices.Contains(by.Roles, "owner") {
				t.Errorf("AC3: the ledger names %+v", applied.Sets[applied.Current].People)
			}
		})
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
		`factory.toml: workflows, rule 1 names repository "moon", and satelle.toml does not hold it`: {"workflows/factory.toml", `category = "substrate"`, `repository = "moon"`},
		`delivery.toml: workflow delivery, step pr, when names repository "moon", and satelle.toml`:  {"workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nwhen = { repository = \"moon\" }"},
		`delivery.toml: workflow delivery, route 1, when names repository "moon", and satelle.toml`:  {"workflows/delivery.toml", "to = \"blocked\"\n\n", "to = \"blocked\"\nwhen = { repository = \"moon\" }\n\n"},
		`factory.toml: gate vet, when names repository "moon", and satelle.toml`:                     {"workflows/factory.toml", `command = "vet"`, "command = \"vet\"\nwhen = { repository = \"moon\" }"},
		`gate facts names skill "gone"`: {"workflows/factory.toml", `review = "fact-check"`, `review = "gone"`},
		`gate facts names agent "gone"`: {"workflows/factory.toml", "review = \"fact-check\"\nagents = [\"reviewer\"]", "review = \"fact-check\"\nagents = [\"gone\"]"},
	} {
		w := newTrial(t)
		w.edit(change[0], change[1], change[2])
		_, err := Check(w.Root)
		holds(t, err, want)
		git(t, w.Root, "commit", "--quiet", "-am", "Break it")
		_, err = w.Apply(t.Context(), ann)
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

func TestApplyRefusesToTakeAwayWhatAnItemUnderWayStillUses(t *testing.T) {
	w := newTrial(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_2", engine.Created{Title: "a story", Repository: "factory"}, ann))
	must(t, w.Book.Move("sto_2", "blocked", "", "stop", ann))
	w.edit("workflows/delivery.toml", `agent = "coder"`, `agent = "writer"`)
	w.edit("workflows/substrate.toml", `agent = "coder"`, `agent = "writer"`)
	w.edit("agents.toml", "[agents.coder]", "[agents.builder]")
	w.edit("satelle.toml", "[repositories.child]", "[repositories.kid]")
	w.edit("satelle.toml", "[repositories.factory]", "[repositories.works]")
	git(t, w.Root, "commit", "--quiet", "-am", "Rename them")
	_, err := w.Apply(t.Context(), ann)
	holds(t, err, "sto_1 has not ended and still uses agent coder, which agents.toml no longer holds")
	holds(t, err, "sto_1 has not ended and still uses repository child, which satelle.toml no longer holds")
	if strings.Contains(err.Error(), "sto_2") {
		t.Fatalf("a story that is stopped holds the change up: %v", err)
	}
	must(t, w.Book.Move("sto_1", "blocked", "", "stop", ann))
	w.apply()
}

func TestTheAgentsOfAnItemAreThoseOfItsStepsGatesRoutesAndQueue(t *testing.T) {
	set := &engine.Set{
		Workflows: map[string]engine.Workflow{
			"one": {Steps: map[string]engine.Step{"a": {Agent: "step", Gates: [][]string{{"g"}}, Needs: []string{"n"}, Queue: "q"}}, Routes: []engine.Route{{Gates: [][]string{{"r"}}}}},
			"two": {Steps: map[string]engine.Step{"b": {Agent: "queue", Queue: "q"}}},
			"far": {Steps: map[string]engine.Step{"c": {Agent: "far"}}},
		},
		Gates:  map[string]engine.Gate{"g": {Agents: []string{"gate", "step"}}, "r": {Agents: []string{"route"}}, "n": {Agents: []string{"needed"}}},
		Queues: map[string]engine.Queue{"q": {Workflow: "two"}},
	}
	if got := agentsOf(set, "one", map[string]bool{}); !slices.Equal(got, []string{"gate", "needed", "queue", "route", "step"}) {
		t.Fatal(got)
	}
}

func TestWhatRunsIsForItsOwnerAlone(t *testing.T) {
	w := newTrial(t)
	must(t, os.Chmod(w.runtime(), 0o755))
	must(t, os.Chmod(w.runtime("ledger.db"), 0o644))
	must(t, w.Close())
	f, err := Open(w.Root)
	must(t, err)
	w.Factory = f
	w.apply()
	w.story("sto_1", "child")
	w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: git(t, w.Root, "rev-parse", "HEAD")})
	w.ask(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, session{id: "s", dir: w.child, prompt: "a prompt"}, nil)
	held, err := w.lock()
	must(t, err)
	defer held.Close()
	if info, _ := os.Stat(w.runtime()); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder is %o", info.Mode().Perm())
	}
	read := 0
	must(t, filepath.WalkDir(w.runtime(), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d.Name() == "commits" || filepath.Dir(path) == w.runtime("work") {
				return filepath.SkipDir
			}
			return err
		}
		read++
		if info, _ := d.Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %o", path, info.Mode().Perm())
		}
		return nil
	}))
	if read < 7 {
		t.Fatalf("only %d files were looked at", read)
	}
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
	room := func(id, agent, want string, wantFull bool) {
		t.Helper()
		if got, full := w.room(t.Context(), engine.Action{Item: id, Agent: agent}); got != want || full != wantFull {
			t.Errorf("%s: %q, %t and not %q, %t", id, got, full, want, wantFull)
		}
	}
	if got, full := w.room(t.Context(), engine.Action{Item: "sto_1"}); !full || !strings.Contains(got, "the pressure of this machine cannot be read, and cpu has a limit: ") {
		t.Errorf("a limit that cannot be kept is passed over: %q", got)
	}
	write(t, filepath.Join(pressureDir, "cpu"), "some avg10=41.50 avg60=1.00 avg300=0.00 total=1\n")
	room("sto_1", "", "this machine is under pressure: cpu is at 42 of the 30 allowed", true)
	write(t, filepath.Join(pressureDir, "cpu"), "some avg10=4.50 avg60=99.00 avg300=0.00 total=1\n")
	room("sto_1", "", "", false)
	w.count("sto_1", 1)
	w.count("sto_2", 1)
	room("sto_3", "", "this machine works on 2 of 2 items", true)
	room("sto_1", "", "", false)
	w.count("sto_2", -1)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child", Workflow: "article"}, ann))
	due, err := w.Book.Due()
	must(t, err)
	must(t, w.Book.Do(due[0], satelle, worker))
	room("sto_1", "writer", "", false)
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	git(t, w.Root, "commit", "--quiet", "-am", "Set another limit")
	w.apply()
	room("sto_3", "writer", "agent writer has 1 of 1 sessions open", false)
	room("sto_3", "reviewer", "", false)
}
