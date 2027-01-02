package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) allows(ends string, more string) {
	w.t.Helper()
	at := filepath.Join(w.Root, folder, configFile)
	write(w.t, at, read(w.t, filepath.Dir(at), configFile)+"[trial]\nends = [\""+ends+"\"]\n"+more)
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "Allow trials")
	w.apply()
}

func (w *trial) beside(change func()) (commit string) {
	w.t.Helper()
	main := git(w.t, w.Root, "symbolic-ref", "--short", "HEAD")
	git(w.t, w.Root, "checkout", "--quiet", "-B", "beside")
	change()
	git(w.t, w.Root, "add", "--all")
	git(w.t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Try it")
	commit = git(w.t, w.Root, "rev-parse", "HEAD")
	git(w.t, w.Root, "checkout", "--quiet", main)
	return commit
}

func (w *trial) try(commit string) (string, error) {
	w.t.Helper()
	file := filepath.Join(w.t.TempDir(), "story.toml")
	write(w.t, file, "title = \"Try\"\ntext = \"a text\"\nrepository = \"child\"\n")
	id, _, err := w.NewTrial(w.t.Context(), file, commit, Caller{Actor: ann})
	return id, err
}

func (w *trial) tried(commit string) string {
	w.t.Helper()
	id, err := w.try(commit)
	must(w.t, err)
	return id
}

func TestATrialIsRaisedOnACommitThatIsNotMergedOrApplied(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	source, err := w.source()
	must(t, err)
	commit := w.beside(func() {})
	for _, name := range []string{commit, commit[:12], "beside"} {
		it, err := w.item(w.tried(name))
		must(t, err)
		if it.Trial == nil || it.Trial.Commit != commit || it.Trial.By != "ann" {
			t.Errorf("%s: %+v", name, it.Trial)
		}
	}
	git(t, w.Root, "branch", "-D", "beside")
	if now, _ := w.source(); now != source || w.tree().ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Errorf("%s is applied, or nothing keeps the commit", now)
	}
}

func TestACommitThatCannotBeAppliedIsRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	at := func(name string) string { return filepath.Join(w.Root, folder, name) }
	for want, commit := range map[string]string{
		`names script "small", and scripts/ does not hold it`:                     w.beside(func() { must(t, os.Remove(at("scripts/small"))) }),
		`write model = "small" with effort = "high"`:                              w.beside(func() { write(t, at(agentsFile), agentText("coder", "claude", "small-high", "")) }),
		"unknown key colour":                                                      w.beside(func() { w.edit("workflows/small.toml", "start =", "colour = 1\nstart =") }),
		"the factory repository has no commit nowhere":                            "nowhere",
		"commit " + strings.Repeat("0", 40) + " is not in " + w.Root + ", and th": strings.Repeat("0", 40),
	} {
		_, err := w.try(commit)
		holds(t, err, want)
	}
	if n := len(w.Items()); n != 0 {
		t.Errorf("%d stories were raised", n)
	}
}

func TestATrialTakesWorkflowGateScriptSkillAndAgentFromItsCommit(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		w.allows("approval", "")
		commit := w.beside(func() {
			w.edit("workflows/delivery.toml", `gates = ["story-shape"]`, `gates = ["another"]`)
			w.edit("workflows/factory.toml", "[gates.story-shape]\ncommand = \"story-shape\"", "[gates.another]\ncommand = \"story-shape\"")
			w.edit("agents.toml", "planner-model", "another-model")
			write(t, filepath.Join(w.Root, folder, "skills/plan.md"), "Plan it another way.\n")
			script := filepath.Join(w.Root, folder, "scripts/story-shape")
			write(t, script, "#!/bin/sh\necho judged another way\n")
		})
		w.story("sto_1", "child")
		tried := w.tried(commit)
		must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
		must(t, w.Book.Revise(tried, w.revision(tried), ann))
		due, err := w.Book.Due()
		must(t, err)
		source, _ := w.source()
		for id, want := range map[string]struct{ source, gate, model, skill string }{
			"sto_1": {source, "story-shape", "planner-model", "Say how the story will be built."},
			tried:   {commit, "another", "another-model", "Plan it another way."},
		} {
			i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
			if a := due[i]; a.Gate != want.gate || a.Source != want.source {
				t.Errorf("%s has gate %s of %s", id, a.Gate, a.Source)
			}
			r := w.runner(w.command).Run(t.Context(), due[i])
			if other := r.Reason == "judged another way"; other != (id == tried) {
				t.Errorf("%s: its script said %q", id, r.Reason)
			}
			_, agent, asked, err := w.session(t.Context(), engine.Action{Item: id, Kind: engine.KindAgent, Agent: "planner", Skill: "plan", Family: "gemini", Source: want.source})
			must(t, err)
			if agent.Model != want.model || !strings.Contains(asked.prompt, want.skill) {
				t.Errorf("%s: %s is told %q", id, agent.Model, asked.prompt)
			}
		}
	})
}

func TestAProgramFromBeforeTrialsCannotTakeOne(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	id := w.tried(w.beside(func() {}))
	events, err := w.Log(id)
	must(t, err)
	if events[0].Operation != "engine.tried" {
		t.Errorf("a program from before could follow %s", events[0].Operation)
	}
	w.edit("satelle.toml", "[trial]\nends = [\"first\"]\n", "")
	write(t, filepath.Join(w.Root, folder, "workflows/trial.toml"), "[trial]\nends = [\"first\"]\n")
	_, err = Check(w.Root)
	holds(t, err, "trial.toml: unknown key trial")
}

func TestTheCommitCannotWidenItsSecrets(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.vault("echo a-value")
	w.allows("approval", "secrets = [\"BUILDER\"]\n")
	uses := func(secret string) {
		w.edit("workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\""+secret+"\"]")
	}
	for want, change := range map[string]func(){
		"it uses secret OPERATOR, which a trial may not": func() {
			uses("OPERATOR")
			w.edit("satelle.toml", "ends = [\"approval\"]\nsecrets = [\"BUILDER\"]", "ends = [\"approval\"]\nsecrets = [\"BUILDER\", \"OPERATOR\"]")
		},
		"agents.coder.sign_in names SOME_TOKEN, which no applied agent signs in with": func() {
			w.edit("agents.toml", "[agents.coder]", "[agents.coder]\nsign_in = [\"SOME_TOKEN\"]")
		},
	} {
		_, err := w.try(w.beside(change))
		holds(t, err, want)
	}
	id := w.tried(w.beside(func() { uses("BUILDER") }))
	if it, _ := w.item(id); !slices.Equal(it.Trial.Secrets, []string{"BUILDER"}) || !slices.Equal(it.Trial.Ends, []string{"approval"}) {
		t.Errorf("%+v", it.Trial)
	}
	w.edit("satelle.toml", "[trial]\nends = [\"approval\"]\nsecrets = [\"BUILDER\"]", "[trial]\nends = [\"approval\"]\nsecrets = [\"NOBODY\"]")
	_, err := Check(w.Root)
	holds(t, err, `satelle.toml: trial names secret "NOBODY"`)
}

func TestApplyIsNotHeldUpByTheAgentsOfATrial(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.allows("approval", "")
	w.tried(w.beside(func() { w.edit("agents.toml", "coder-model", "another-model") }))
	w.edit("agents.toml", "[agents.planner]", "[agents.guest]")
	w.edit("workflows/delivery.toml", `agent = "planner"`, `agent = "guest"`)
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Next")
	w.apply()
}

func TestATrialDoesNotChangeTheHealthOfAnAppliedAgent(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		w.allows("approval", "")
		same := w.tried(w.beside(func() { w.edit("agents.toml", "coder-model", "another-model") }))
		if got := w.needOf(t.Context(), same, "planner"); got != agentOf("planner") {
			t.Errorf("an agent that is the same is %q", got)
		}
		if got := w.needOf(t.Context(), same, "coder"); got == agentOf("coder") || !strings.HasPrefix(got, "agent coder of commit ") {
			t.Errorf("an agent that differs is %q", got)
		}
		if got := w.needOf(t.Context(), "sto_1", "coder"); got != agentOf("coder") {
			t.Errorf("an ordinary story needs %q", got)
		}
		w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
		must(t, w.learn(t.Context()))
		kept, err := w.checked()
		must(t, err)
		if kept["coder"].Model != "coder-model" {
			t.Errorf("the applied agent is known as %+v", kept["coder"])
		}
		commit := w.trialOf(same)
		if _, ok := w.able.found[agentAt("coder", commit)]; !ok || w.able.found[commitOf(commit)].fault != "" {
			t.Errorf("%+v", w.able.found)
		}
	})
}

func TestTheBranchesOfATrialThatIsOverLeaveTheGitRemote(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	bares := map[string]string{w.Root: "", w.child: ""}
	for from := range bares {
		bare := filepath.Join(t.TempDir(), "bare.git")
		git(t, from, "clone", "--quiet", "--bare", from, bare)
		git(t, from, "remote", "add", "origin", bare)
		bares[from] = bare
	}
	commit := w.beside(func() {})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "The change", Repository: "factory"}, ann))
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit}, satelle))
	id := w.tried(commit)
	p, err := w.made(t.Context(), id)
	must(t, err)
	work := w.commit(p, "work")
	must(t, w.Book.Revise(id, w.revision(id), satelle))
	fails := func(s string) { t.Error(s) }
	w.shareWork(t.Context(), fails, func(do func()) { do() })
	w.exchange(t.Context(), fails)
	branches := map[string]string{w.Root: shared(id, commit), w.child: shared(id, work)}
	there := func(want bool) {
		t.Helper()
		for from, ref := range branches {
			if got := strings.Contains(git(t, bares[from], "for-each-ref", "--format=%(refname)"), ref); got != want {
				t.Fatalf("%s is at the remote of %s: %t", ref, from, got)
			}
		}
	}
	there(true)
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: "another"}, satelle))
	w.carry(id, engine.KindEnd)
	w.swept = time.Time{}
	w.exchange(t.Context(), fails)
	there(false)
	w.tidy(t.Context(), fails)
	if exists(p.dir) {
		t.Error("the worktree stays")
	}
}

func TestAScriptDoesNotRewordOrWriteToATrialThatAScriptRaised(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.edit("workflows/small.toml", `command = "small"`, "command = \"small\"\nprime = true\ntrials = 1")
	w.allows("first", "")
	commit := w.beside(func() {})
	w.story("sto_1", "factory")
	w.story("sto_2", "child")
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit}, satelle))
	due, err := w.Book.Due()
	must(t, err)
	must(t, w.Book.Do(due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })], satelle, "here"))
	script := func(item string) Caller { return Caller{Actor: satelle, Inside: ofScript, Item: item, Proven: true} }
	file := filepath.Join(t.TempDir(), "story.toml")
	write(t, file, "title = \"Try\"\nrepository = \"child\"\n")
	id, _, err := w.NewTrial(t.Context(), file, commit, script("sto_1"))
	must(t, err)
	const refused = "no script of another item changes it"
	claims := script(id)
	claims.Proven = false
	for who, by := range map[string]Caller{"the one that raised it": script("sto_1"), "one of another item": script("sto_2"), "one that only claims it": claims} {
		if err := w.MayTouch(by, id); err == nil || !strings.Contains(err.Error(), refused) {
			t.Errorf("a script, %s: %v", who, err)
		}
	}
	must(t, w.MayTouch(script(id), id))
	must(t, w.MayTouch(Caller{Actor: ann}, id))
	must(t, w.MayTouch(script("sto_2"), "sto_1"))
	must(t, w.MayTouch(script("sto_2"), w.tried(commit)))
}
