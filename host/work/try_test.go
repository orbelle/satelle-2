package work_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestATrialIsRaisedOnACommitThatIsNotMergedOrApplied(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Allows("first", "")
	source, err := w.Source()
	hosttest.Must(t, err)
	commit := w.Beside(func() {})
	for _, name := range []string{commit, commit[:12], "beside"} {
		it, err := w.Item(w.Tried(name))
		hosttest.Must(t, err)
		if it.Trial == nil || it.Trial.Commit != commit || it.Trial.By != "ann" {
			t.Errorf("%s: %+v", name, it.Trial)
		}
	}
	hosttest.Git(t, w.Root, "branch", "-D", "beside")
	if now, _ := w.Source(); now != source || w.Tree().Ref(t.Context(), "refs/satelle/applied/"+commit) != commit {
		t.Errorf("%s is applied, or nothing keeps the commit", now)
	}
}

func TestACommitThatCannotBeAppliedIsRefusedWithTheReason(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Allows("first", "")
	at := func(name string) string { return filepath.Join(w.Root, factory.Folder, name) }
	for want, commit := range map[string]string{
		`names script "small", and scripts/ does not hold it`: w.Beside(func() { hosttest.Must(t, os.Remove(at("scripts/small"))) }),
		`write model = "small" with effort = "high"`: w.Beside(func() {
			hosttest.Write(t, at(factory.AgentsFile), hosttest.AgentText("coder", "claude", "small-high", ""))
		}),
		"unknown key colour":                                                      w.Beside(func() { w.Edit("workflows/small.toml", "start =", "colour = 1\nstart =") }),
		"the factory repository has no commit nowhere":                            "nowhere",
		"commit " + strings.Repeat("0", 40) + " is not in " + w.Root + ", and th": strings.Repeat("0", 40),
	} {
		_, err := w.Try(commit)
		hosttest.Holds(t, err, want)
	}
	if n := len(w.Items()); n != 0 {
		t.Errorf("%d stories were raised", n)
	}
}

func TestATrialTakesWorkflowGateScriptSkillAndAgentFromItsCommit(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Allows("approval", "")
	commit := w.Beside(func() {
		w.Edit("workflows/delivery.toml", `gates = ["story-shape"]`, `gates = ["another"]`)
		w.Edit("workflows/factory.toml", "[gates.story-shape]\ncommand = \"story-shape\"", "[gates.another]\ncommand = \"story-shape\"")
		w.Edit("agents.toml", "planner-model", "another-model")
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "skills/plan.md"), "Plan it another way.\n")
		script := filepath.Join(w.Root, factory.Folder, "scripts/story-shape")
		hosttest.Write(t, script, "#!/bin/sh\necho judged another way\n")
	})
	w.Story("sto_1", "child")
	tried := w.Tried(commit)
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	hosttest.Must(t, w.Book.Revise(tried, w.RevisionOf(tried), hosttest.Ann))
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	source, _ := w.Source()
	for id, want := range map[string]struct{ source, gate, model, skill string }{
		"sto_1": {source, "story-shape", "planner-model", "Say how the story will be built."},
		tried:   {commit, "another", "another-model", "Plan it another way."},
	} {
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if a := due[i]; a.Gate != want.gate || a.Source != want.source {
			t.Errorf("%s has gate %s of %s", id, a.Gate, a.Source)
		}
		r := w.Runner(w.RunCommand).Run(t.Context(), due[i])
		if other := r.Reason == "judged another way"; other != (id == tried) {
			t.Errorf("%s: its script said %q", id, r.Reason)
		}
		_, agent, asked, err := w.Session(t.Context(), engine.Action{Item: id, Kind: engine.KindAgent, Agent: "planner", Skill: "plan", Family: "gemini", Source: want.source})
		hosttest.Must(t, err)
		if agent.Model != want.model || !strings.Contains(asked.Prompt, want.skill) {
			t.Errorf("%s: %s is told %q", id, agent.Model, asked.Prompt)
		}
	}
}

func TestAProgramFromBeforeTrialsCannotTakeOne(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Allows("first", "")
	id := w.Tried(w.Beside(func() {}))
	events, err := w.Log(id)
	hosttest.Must(t, err)
	if events[0].Operation != "engine.tried" {
		t.Errorf("a program from before could follow %s", events[0].Operation)
	}
	w.Edit("satelle.toml", "[trial]\nends = [\"first\"]\n", "")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows/trial.toml"), "[trial]\nends = [\"first\"]\n")
	_, err = factory.Check(w.Root)
	hosttest.Holds(t, err, "trial.toml: unknown key trial")
}

func TestTheCommitCannotWidenItsSecrets(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Vault("echo a-value")
	w.Allows("approval", "secrets = [\"BUILDER\"]\n")
	uses := func(secret string) {
		w.Edit("workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\""+secret+"\"]")
	}
	for want, change := range map[string]func(){
		"it uses secret OPERATOR, which a trial may not": func() {
			uses("OPERATOR")
			w.Edit("satelle.toml", "ends = [\"approval\"]\nsecrets = [\"BUILDER\"]", "ends = [\"approval\"]\nsecrets = [\"BUILDER\", \"OPERATOR\"]")
		},
		"agents.coder.sign_in names SOME_TOKEN, which no applied agent signs in with": func() {
			w.Edit("agents.toml", "[agents.coder]", "[agents.coder]\nsign_in = [\"SOME_TOKEN\"]")
		},
	} {
		_, err := w.Try(w.Beside(change))
		hosttest.Holds(t, err, want)
	}
	id := w.Tried(w.Beside(func() { uses("BUILDER") }))
	if it, _ := w.Item(id); !slices.Equal(it.Trial.Secrets, []string{"BUILDER"}) || !slices.Equal(it.Trial.Ends, []string{"approval"}) {
		t.Errorf("%+v", it.Trial)
	}
	w.Edit("satelle.toml", "[trial]\nends = [\"approval\"]\nsecrets = [\"BUILDER\"]", "[trial]\nends = [\"approval\"]\nsecrets = [\"NOBODY\"]")
	_, err := factory.Check(w.Root)
	hosttest.Holds(t, err, `satelle.toml: trial names secret "NOBODY"`)
}

func TestApplyIsNotHeldUpByTheAgentsOfATrial(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Allows("approval", "")
	w.Tried(w.Beside(func() { w.Edit("agents.toml", "coder-model", "another-model") }))
	w.Edit("agents.toml", "[agents.planner]", "[agents.guest]")
	w.Edit("workflows/delivery.toml", `agent = "planner"`, `agent = "guest"`)
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Next")
	w.ApplyNow()
}

func TestATrialDoesNotChangeTheHealthOfAnAppliedAgent(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Allows("approval", "")
	same := w.Tried(w.Beside(func() { w.Edit("agents.toml", "coder-model", "another-model") }))
	if got := w.NeedOf(t.Context(), same, "planner"); got != factory.AgentOf("planner") {
		t.Errorf("an agent that is the same is %q", got)
	}
	if got := w.NeedOf(t.Context(), same, "coder"); got == factory.AgentOf("coder") || !strings.HasPrefix(got, "agent coder of commit ") {
		t.Errorf("an agent that differs is %q", got)
	}
	if got := w.NeedOf(t.Context(), "sto_1", "coder"); got != factory.AgentOf("coder") {
		t.Errorf("an ordinary story needs %q", got)
	}
	w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
	hosttest.Must(t, w.Learn(t.Context()))
	kept, err := w.Checked()
	hosttest.Must(t, err)
	if kept["coder"].Model != "coder-model" {
		t.Errorf("the applied agent is known as %+v", kept["coder"])
	}
	commit := w.TrialOf(same)
	if _, ok := w.Able.Found[work.AgentAtCommit("coder", commit)]; !ok || w.Able.Found[work.CommitOf(commit)].Fault != "" {
		t.Errorf("%+v", w.Able.Found)
	}
}

func TestTheBranchesOfATrialThatIsOverLeaveTheGitRemote(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Allows("first", "")
	bares := map[string]string{w.Root: "", w.Child: ""}
	for from := range bares {
		bare := filepath.Join(t.TempDir(), "bare.git")
		hosttest.Git(t, from, "clone", "--quiet", "--bare", from, bare)
		hosttest.Git(t, from, "remote", "add", "origin", bare)
		bares[from] = bare
	}
	commit := w.Beside(func() {})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "The change", Repository: "factory"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit}, factory.Satelle))
	id := w.Tried(commit)
	p, err := w.Made(t.Context(), id)
	hosttest.Must(t, err)
	work := w.Commit(p, "work")
	hosttest.Must(t, w.Book.Revise(id, w.RevisionOf(id), factory.Satelle))
	fails := func(s string) { t.Error(s) }
	w.ShareWork(t.Context(), fails, func(do func()) { do() })
	w.Exchange(t.Context(), fails)
	branches := map[string]string{w.Root: factory.Shared(id, commit), w.Child: factory.Shared(id, work)}
	there := func(want bool) {
		t.Helper()
		for from, ref := range branches {
			if got := strings.Contains(hosttest.Git(t, bares[from], "for-each-ref", "--format=%(refname)"), ref); got != want {
				t.Fatalf("%s is at the remote of %s: %t", ref, from, got)
			}
		}
	}
	there(true)
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: "another"}, factory.Satelle))
	w.CarryKinds(id, engine.KindEnd)
	w.Swept = time.Time{}
	w.Exchange(t.Context(), fails)
	there(false)
	w.Tidy(t.Context(), fails)
	if factory.Exists(p.Dir) {
		t.Error("the worktree stays")
	}
}

func TestAScriptDoesNotRewordOrWriteToATrialThatAScriptRaised(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Edit("workflows/small.toml", `command = "small"`, "command = \"small\"\nprime = true\ntrials = 1")
	w.Allows("first", "")
	commit := w.Beside(func() {})
	w.Story("sto_1", "factory")
	w.Story("sto_2", "child")
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit}, factory.Satelle))
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Do(due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })], factory.Satelle, "here"))
	script := func(item string) factory.Caller {
		return factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, Item: item, Proven: true}
	}
	file := filepath.Join(t.TempDir(), "story.toml")
	hosttest.Write(t, file, "title = \"Try\"\nrepository = \"child\"\n")
	id, _, err := w.NewTrial(t.Context(), file, commit, script("sto_1"))
	hosttest.Must(t, err)
	const refused = "no script of another item changes it"
	claims := script(id)
	claims.Proven = false
	for who, by := range map[string]factory.Caller{"the one that raised it": script("sto_1"), "one of another item": script("sto_2"), "one that only claims it": claims} {
		if err := w.MayTouch(by, id); err == nil || !strings.Contains(err.Error(), refused) {
			t.Errorf("a script, %s: %v", who, err)
		}
	}
	hosttest.Must(t, w.MayTouch(script(id), id))
	hosttest.Must(t, w.MayTouch(factory.Caller{Actor: hosttest.Ann}, id))
	hosttest.Must(t, w.MayTouch(script("sto_2"), "sto_1"))
	hosttest.Must(t, w.MayTouch(script("sto_2"), w.Tried(commit)))
}
