package host

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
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

func TestAC2CheckNamesARoleNobodyHasAndASecretNoRepositoryMayUse(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.edit("satelle.toml", "[repositories.child]", "[people]\nann = [\"owner\", \"editor\"]\n[secrets.TOKEN]\ncommand = \"vet\"\n[repositories.child]\nsecrets = [\"TOKEN\"]")
	w.edit("workflows/release.toml", `command = "find-cause"`, `person = "ann"`)
	w.edit("workflows/factory.toml", "at_once = 1", "at_once = 1\nby = [\"nobody\", \"editor\"]")
	w.edit("workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\"TOKEN\"]")
	w.edit("workflows/factory.toml", `command = "vet"`, "command = \"vet\"\nsecrets = [\"TOKEN\"]")
	if notes, err := Check(w.Root); err != nil || len(notes) != 0 {
		t.Fatalf("all is filled in, and check says %v %v", notes, err)
	}
	w.edit("satelle.toml", `secrets = ["TOKEN"]`, "")
	w.edit("satelle.toml", `"owner", "editor"`, "")
	w.edit("satelle.toml", "ann =", "bo =")
	w.edit("workflows/substrate.toml", `by = ["owner", "orchestrator"]`, `by = ["owner", "lawyer"]`)
	notes, err := Check(w.Root)
	must(t, err)
	want := []string{
		"delivery.toml: workflow delivery, step pr uses secret TOKEN, and no repository in satelle.toml may use it",
		"release.toml: workflow release, step find-cause is for ann, and people in satelle.toml names nobody who is that",
		"substrate.toml: workflow substrate, route 3 is for owner or lawyer, and people in satelle.toml names nobody who is that",
		"factory.toml: gate editor is for editor, and people in satelle.toml names nobody who is that",
		"factory.toml: gate owner is for owner, and people in satelle.toml names nobody who is that",
		"factory.toml: gate vet uses secret TOKEN, and no repository in satelle.toml may use it",
		"factory.toml: queue release is for nobody or editor, and people in satelle.toml names nobody who is that",
	}
	if !slices.Equal(notes, want) {
		t.Errorf("check says\n%s", strings.Join(notes, "\n"))
	}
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
	proc(t)
	room := func(id, agent, want string, wantFull bool) {
		t.Helper()
		if got, full := w.room(t.Context(), engine.Action{Item: id, Agent: agent}); got != want || full != wantFull {
			t.Errorf("%s: %q, %t and not %q, %t", id, got, full, want, wantFull)
		}
	}
	if got, full := w.room(t.Context(), engine.Action{Item: "sto_1"}); !full || !strings.Contains(got, "the pressure of this machine cannot be read, and cpu has a limit: ") {
		t.Errorf("a limit that cannot be kept is passed over: %q", got)
	}
	write(t, filepath.Join(procDir, "pressure", "cpu"), "some avg10=41.50 avg60=1.00 avg300=0.00 total=1\n")
	room("sto_1", "", "this machine is under pressure: cpu is at 42 of the 30 allowed", true)
	write(t, filepath.Join(procDir, "pressure", "cpu"), "some avg10=4.50 avg60=99.00 avg300=0.00 total=1\n")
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

func TestTheKeysOfTheLoadAreChecked(t *testing.T) {
	read := func(machine string) (Config, error) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, configFile), "name = \"trial\"\n[machine]\nitems = 2\n"+machine)
		return configIn(dir)
	}
	const waits = "down = \"1m\"\nup = \"2m\"\n"
	for machine, want := range map[string]string{
		"[machine.pressure]\ncpu = 30\n[machine.load]\ncpu = 80\n" + waits: "machine.load and machine.pressure do not go together",
		"[machine.load]\n" + waits:                               "machine.load: it needs a limit",
		"[machine.load]\ncpu = 101\n" + waits:                    "machine.load: the limit of cpu use is 101",
		"[machine.load]\nmemory = -1\n" + waits:                  "machine.load: the limit of free memory is -1",
		"[machine.load]\npressure = { io = 200 }\n" + waits:      "machine.load: the limit of io pressure is 200",
		"[machine.load]\ncpu = 80\nup = \"2m\"\n":                "machine.load: it needs down and up",
		"[machine.load]\ncpu = 80\ndown = \"1m\"\nup = \"0s\"\n": "machine.load: it needs down and up",
		"[machine.load]\ncpu = 80\ncolour = 1\n":                 "unknown key machine.load.colour",
	} {
		_, err := read(machine)
		holds(t, err, want)
	}
	c, err := read("[machine.load]\ncpu = 80\nmemory = 10\npressure = { cpu = 1, memory = 2, io = 3 }\n" + waits)
	want := Limits{CPU: 80, Memory: 10, Pressure: Pressure{1, 2, 3}, Down: engine.Duration(time.Minute), Up: engine.Duration(2 * time.Minute)}
	if err != nil || *c.Machine.Load != want {
		t.Errorf("%+v %v", c.Machine.Load, err)
	}
}

func config(t *testing.T, text string) (Config, error) {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, configFile), "name = \"trial\"\n"+text)
	return configIn(dir)
}

func TestAC7TheKeysOfParallelHaveDefaultsAndAreChecked(t *testing.T) {
	for text, want := range map[string]string{
		"[parallel]\nhistory = \"1d\"\n":                 "parallel.limit is missing",
		"[parallel]\nlimit = -1\n":                       "parallel.limit is missing",
		"[parallel]\nlimit = 6\nleast = 2\n":             "parallel.least is 2",
		"[parallel]\nlimit = 6\nwaiting = -1\n":          "parallel.waiting is -1",
		"[parallel]\nlimit = 6\nmachines = 2\n":          "unknown key parallel.machines",
		"[machine]\nitems = -1\n[parallel]\nlimit = 6\n": "machine.items is missing",
	} {
		_, err := config(t, text)
		holds(t, err, want)
	}
	day := engine.Duration(24 * time.Hour)
	for text, want := range map[string]engine.Parallel{
		"[parallel]\nlimit = 6\n": {Limit: 6, History: 7 * day, Least: 5, Waiting: 6},
		"[parallel]\nlimit = 6\nhistory = \"2d\"\nleast = 3\nwaiting = 1\n": {Limit: 6, History: 2 * day, Least: 3, Waiting: 1},
	} {
		if c, err := config(t, text); err != nil || *c.Parallel != want {
			t.Errorf("AC7: %+v %v", c.Parallel, err)
		}
	}
}

func TestAC2TheHardLimitStandsInForItems(t *testing.T) {
	assumed := &Limits{CPU: 85, Memory: 10, Down: engine.Duration(time.Minute), Up: engine.Duration(3 * time.Minute), Assumed: true}
	for _, c := range []struct {
		text  string
		items int
		load  *Limits
	}{
		{"[parallel]\nlimit = 6\n", 6, assumed},
		{"[machine]\nitems = 2\n[parallel]\nlimit = 6\n", 2, assumed},
		{"[machine]\nitems = 9\n[parallel]\nlimit = 6\n", 6, assumed},
		{"[machine]\nitems = 9\n", 9, nil},
		{"[machine.pressure]\ncpu = 30\n[parallel]\nlimit = 6\n", 6, nil},
		{"[machine.load]\ncpu = 50\ndown = \"1m\"\nup = \"1m\"\n[parallel]\nlimit = 6\n", 6, &Limits{CPU: 50, Down: engine.Duration(time.Minute), Up: engine.Duration(time.Minute)}},
	} {
		got, err := config(t, c.text)
		if err != nil || got.Machine.Items != c.items || !reflect.DeepEqual(got.Machine.Load, c.load) {
			t.Errorf("AC2: %q gives %d items and %+v: %v", c.text, got.Machine.Items, got.Machine.Load, err)
		}
	}
	unread := cloud.Measure{Name: cpuUse, Fault: "gone"}
	if why := assumed.past(unread); why != "" {
		t.Errorf("AC2: a measure that cannot be read counts against the default: %s", why)
	}
	if why := (Limits{CPU: 50}).past(unread); why == "" {
		t.Error("AC2: a measure with a limit that is written and that cannot be read does not count")
	}
}

func (w *trial) begin(id, worker string) engine.Action {
	w.t.Helper()
	due, err := w.Book.Due()
	must(w.t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
	if i < 0 {
		w.t.Fatalf("nothing of %s is due: %+v", id, due)
	}
	must(w.t, w.Book.Do(due[i], satelle, worker))
	return due[i]
}

func TestWorkGoesOnWhenTheNumberFallsAndOneItemCanAlwaysRun(t *testing.T) {
	w := newSmall(t)
	proc(t)
	w.edit("satelle.toml", "items = 2", "items = 2\n[machine.load]\ncpu = 80\ndown = \"15s\"\nup = \"1m\"")
	git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.apply()
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	w.begin("sto_1", worker)
	w.begin("sto_2", worker)
	start := time.Now()
	for i := range 3 {
		stat(t, 100*i, 0)
		must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
	}
	room := func(id string) string {
		why, _ := w.room(t.Context(), engine.Action{Item: id, Step: "first"})
		return why
	}
	if got := room("sto_3"); got != "this machine works on 2 of 1 items" {
		t.Errorf("a third item: %q", got)
	}
	if one, two := room("sto_1"), room("sto_2"); one != "" || two != "" {
		t.Errorf("work that runs is held up: %q, %q", one, two)
	}
	if held := w.held()[worker]; len(held) != 2 {
		t.Errorf("work was stopped: %+v", held)
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Lapse(id, worker, "it is over", satelle))
	}
	if got := room("sto_3"); got != "" {
		t.Errorf("with nothing running and under full load: %q", got)
	}
}

func TestASecondItemWaitsForAFullGroup(t *testing.T) {
	w := newSmall(t)
	path := filepath.Join(w.Root, folder, "workflows", "rules.toml")
	write(t, path, "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n[[workflows.rule]]\nworkflow = \"small\"\n")
	git(t, w.Root, "commit", "--quiet", "-am", "Limit a group")
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, ann))
	a := w.begin("sto_1", worker)
	const full = "group heavy has 1 of 1 items on this machine"
	room := func(id, step, want string) {
		t.Helper()
		if got, full := w.room(t.Context(), engine.Action{Item: id, Step: step}); got != want || full {
			t.Errorf("%s at %s: %q, %t and not %q", id, step, got, full, want)
		}
	}
	room("sto_2", "first", full)
	room("sto_2", "last", "")
	room("sto_1", "first", "")
	w.count("sto_2", 1)
	room("sto_2", "first", full)
	other := engine.Action{Item: "sto_2", Step: "first"}
	if got, _ := w.crowded(t.Context(), other, w.held()["host 2"], "it", 2); got != "" {
		t.Errorf("another host is held to the count of this one: %q", got)
	}
	if got, _ := w.crowded(t.Context(), other, map[string][]engine.Action{"sto_1": {a}}, "it", 2); got != "group heavy has 1 of 1 items on it" {
		t.Errorf("another host that is full: %q", got)
	}
}

func TestAC1ApplyRecordsTheNamesOfTheRepositories(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		if got := applied.Sets[applied.Current].Repositories; !slices.Equal(got, []string{"child", "factory"}) {
			t.Errorf("AC1: the ledger names the repositories %v", got)
		}
	})
}
