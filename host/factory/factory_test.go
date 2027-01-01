package factory_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestApplyReadsOnlyWhatIsCommitted(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("workflows/delivery.toml", `start = "backlog"`, `start = "nowhere"`)
	w.ApplyNow()
	source, err := w.Source()
	hosttest.Must(t, err)
	if head := hosttest.Git(t, w.Root, "rev-parse", "HEAD"); source != head {
		t.Fatalf("the source is %s and not the commit %s", source, head)
	}
	a, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	if err != nil || !a.Already {
		t.Fatalf("applying again: %+v %v", a, err)
	}
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Break it")
	_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	hosttest.Holds(t, err, "nowhere")
	if now, _ := w.Source(); now != source {
		t.Fatal("what was refused is applied")
	}
}

func TestApplyRecordsThePeopleAlsoForTheSameCommit(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Edit("satelle.toml", "[machine]\n", "[machine]\n[people]\nann = [\"owner\"]\nbo = []\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Name the people")
	set, _, err := w.Load(t.Context(), hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
	hosttest.Must(t, err)
	set.People = nil
	_, err = w.Book.Apply(set, hosttest.Ann)
	hosttest.Must(t, err)
	for _, already := range []bool{false, true} {
		a, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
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
		"satelle.toml: unknown key machine.colour":                                 {"satelle.toml", "[machine]\n", "[machine]\ncolour = 1\n"},
		"satelle.toml: name is missing":                                            {"satelle.toml", `name = "trial"`, ""},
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
		`factory.toml: workflows, rule 1 names repository "moon", and satelle.toml does not hold it`:          {"workflows/factory.toml", `category = "substrate"`, `repository = "moon"`},
		`delivery.toml: workflow delivery, step pr, when names repository "moon", and satelle.toml`:           {"workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nwhen = { repository = \"moon\" }"},
		`delivery.toml: workflow delivery, route 1, when names repository "moon", and satelle.toml`:           {"workflows/delivery.toml", "to = \"blocked\"\n\n", "to = \"blocked\"\nwhen = { repository = \"moon\" }\n\n"},
		`factory.toml: gate vet, when names repository "moon", and satelle.toml`:                              {"workflows/factory.toml", `command = "vet"`, "command = \"vet\"\nwhen = { repository = \"moon\" }"},
		"gate legal: it has no_place, and only a gate with a command or a cold reader can go without a place": {"workflows/factory.toml", "[gates.legal]", "[gates.legal]\nno_place = true"},
		`gate facts names skill "gone"`: {"workflows/factory.toml", `review = "fact-check"`, `review = "gone"`},
		`gate facts names agent "gone"`: {"workflows/factory.toml", "review = \"fact-check\"\nagents = [\"reviewer\"]", "review = \"fact-check\"\nagents = [\"gone\"]"},
		"agents.toml: agents.reviewer has no_tools, and Satelle cannot take all tools away from grok":                 {"agents.toml", "[agents.reviewer]", "[agents.reviewer]\nno_tools = true"},
		"agents.toml: agents.planner has no_tools, and Satelle cannot take all tools away from agy":                   {"agents.toml", "[agents.planner]", "[agents.planner]\nno_tools = true"},
		"agents.toml: agents.coder has no_tools, and its fallback writer has not":                                     {"agents.toml", "[agents.coder]", "[agents.coder]\nno_tools = true\nfallback = \"writer\""},
		"workflow delivery, step code: agent coder has no_tools, and only a cold reader can go without tools":         {"agents.toml", "[agents.coder]", "[agents.coder]\nno_tools = true"},
		"gate facts: it has no_tools, and Satelle cannot take all tools away from grok, which agent reviewer runs on": {"workflows/factory.toml", `review = "fact-check"`, "review = \"fact-check\"\nno_tools = true"},
		"gate facts: it has no_tools, and Satelle cannot take all tools away from agy, which agent planner runs on":   {"workflows/factory.toml", "review = \"fact-check\"\nagents = [\"reviewer\"]", "review = \"fact-check\"\nno_tools = true\nagents = [\"planner\"]"},
		"actions.do: it needs an agent, a skill, and refusals of at least 1":                                          {"satelle.toml", "[machine]\n", "[machine]\n[actions.do]\nskill = \"plan\"\nrefusals = 1\n"},
		"actions.decide: it needs an agent, a skill, and refusals of at least 1":                                      {"satelle.toml", "[machine]\n", "[machine]\n[actions.decide]\nagent = \"reviewer\"\nrefusals = 1\n"},
		"actions.decide: it needs an agent, a skill, and refusals of":                                                 {"satelle.toml", "[machine]\n", "[machine]\n[actions.decide]\nagent = \"reviewer\"\nskill = \"plan\"\n"},
		"actions.do: it needs an agent, a skill, and refusals of at least":                                            {"satelle.toml", "[machine]\n", "[machine]\n[actions.do]\nagent = \"reviewer\"\nskill = \"plan\"\nrefusals = 0\n"},
		`satelle.toml: actions.do names agent "gone", and agents.toml does not hold it`:                               {"satelle.toml", "[machine]\n", "[machine]\n[actions.do]\nagent = \"gone\"\nskill = \"plan\"\nrefusals = 1\n"},
		`satelle.toml: actions.decide names skill "gone", and skills/ does not hold gone.md`:                          {"satelle.toml", "[machine]\n", "[machine]\n[actions.decide]\nagent = \"reviewer\"\nskill = \"gone\"\nrefusals = 1\n"},
		"actions: dealt is -1, which is below 0":                                                                      {"satelle.toml", "[machine]\n", "[machine]\n[actions]\ndealt = -1\n"},
		`actions: first is "owner", and only "orchestrator" can be`:                                                   {"satelle.toml", "[machine]\n", "[machine]\n[actions]\nfirst = \"owner\"\n"},
		"actions: at_once is 0, which is below 1":                                                                     {"satelle.toml", "[machine]\n", "[machine]\n[actions]\nat_once = 0\n"},
		`roles.user: "aks" is not a right: the rights are ask, follow`:                                                {"satelle.toml", "[machine]\n", "[machine]\n[roles]\nuser = [\"aks\"]\nadmin = [\"manage\"]\n[people]\nann = [\"admin\"]\n"},
		"actions.allow: it needs an agent, a skill, and refusals of at least 1":                                       {"satelle.toml", "[machine]\n", "[machine]\n[actions.allow]\nagent = \"reviewer\"\nrefusals = 1\n"},
		`satelle.toml: actions.allow names agent "gone", and agents.toml does not hold it`:                            {"satelle.toml", "[machine]\n", "[machine]\n[actions.allow]\nagent = \"gone\"\nskill = \"plan\"\nrefusals = 1\n"},
		`satelle.toml: actions.allow names skill "gone", and skills/ does not hold gone.md`:                           {"satelle.toml", "[machine]\n", "[machine]\n[actions.allow]\nagent = \"reviewer\"\nskill = \"gone\"\nrefusals = 1\n"},
		"actions: allow_at_once is 0, which is below 1":                                                               {"satelle.toml", "[machine]\n", "[machine]\n[actions]\nallow_at_once = 0\n"},
		"actions: at_once is -1, which is below 1":                                                                    {"satelle.toml", "[machine]\n", "[machine]\n[actions]\nat_once = -1\n"},

		`satelle.toml: pool needs command, secret and idle, and both idle and time are above 0`: {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\nsecret = \"KEY\"\nidle = \"15m\"\n[machine]\n"},
		`satelle.toml: pool needs command, secret and idle, and both idle and time are above `:  {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"build\"\nidle = \"15m\"\n[machine]\n"},
		`satelle.toml: pool needs command, secret and idle, and both idle and time are above`:   {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"build\"\nsecret = \"KEY\"\n[machine]\n"},
		`satelle.toml: pool needs command, secret and idle, and both idle and time are abov`:    {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"build\"\nsecret = \"KEY\"\nidle = \"0s\"\n[machine]\n"},
		`satelle.toml: pool needs command, secret and idle, and both idle and time are abo`:     {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"build\"\nsecret = \"KEY\"\nidle = \"15m\"\ntime = \"0s\"\n[machine]\n"},
		`satelle.toml: pool.command names script "gone", and scripts/ does not hold it`:         {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"gone\"\nsecret = \"KEY\"\nidle = \"15m\"\n[machine]\n"},
		`satelle.toml: pool needs can_run.roles`:                                                {"satelle.toml", "[machine]\n", "[secrets.KEY]\ncommand = \"build\"\n[pool]\ncommand = \"build\"\nsecret = \"KEY\"\nidle = \"15m\"\n[machine]\n"},
	} {
		w := hosttest.NewTrial(t)
		w.Edit(change[0], change[1], change[2])
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
		hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Break it")
		_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
		hosttest.Holds(t, err, want)
		if _, err := w.Source(); err == nil {
			t.Fatalf("%s: it was applied all the same", want)
		}
	}
	w := hosttest.NewTrial(t)
	w.Edit("satelle.toml", "[machine]\n", "[machine]\n[actions]\nfirst = \"orchestrator\"\ndealt = 3\nat_once = 1\nallow_at_once = 1\n[actions.do]\nagent = \"reviewer\"\nskill = \"plan\"\nrefusals = 1\n[actions.decide]\nagent = \"planner\"\nskill = \"plan\"\nrefusals = 2\n[actions.allow]\nagent = \"reviewer\"\nskill = \"plan\"\nrefusals = 1\n")
	if _, err := factory.Check(w.Root); err != nil {
		t.Fatalf("sound settings are refused: %v", err)
	}
	for _, name := range []string{"a/same", "b/same"} {
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", name), "#!/bin/sh\n")
		hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", name), 0o755))
	}
	w.Edit("workflows/delivery.toml", `"build", `, `"a/same", "b/same", `)
	_, err := factory.Check(w.Root)
	hosttest.Holds(t, err, `step code names scripts "a/same" and "b/same", and an agent would call both step-same`)
	w.Edit("workflows/delivery.toml", `"a/same", "b/same", `, `"build", `)
	hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts/pr"), 0o644))
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Break it")
	_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	hosttest.Holds(t, err, `script "pr", which is not executable`)
}

const withoutFor = " is parked and has no for: a story there is listed under Actions as waiting for a person. for can be person, orchestrator or hold"

func TestCheckNamesARoleNobodyHasAndASecretNoRepositoryMayUse(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Edit("satelle.toml", "[repositories.child]", "[people]\nann = [\"owner\", \"editor\"]\n[secrets.TOKEN]\ncommand = \"vet\"\n[repositories.child]\nsecrets = [\"TOKEN\"]")
	w.Edit("workflows/release.toml", `command = "find-cause"`, `person = "ann"`)
	w.Edit("workflows/factory.toml", "at_once = 1", "at_once = 1\nby = [\"nobody\", \"editor\"]")
	w.Edit("workflows/delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\"TOKEN\"]")
	w.Edit("workflows/factory.toml", `command = "vet"`, "command = \"vet\"\nsecrets = [\"TOKEN\"]")
	const editor, owner = "gate editor: it asks editor and has no question, yes and no: satelle status shows the text of the change instead",
		"gate owner: it asks owner and has no question, yes and no: satelle status shows the text of the change instead"
	const cause = "workflow release, step find-cause: it asks ann and has no question, yes and no: satelle status shows only that the work of the step asks"
	if notes, err := factory.Check(w.Root); err != nil || !slices.Equal(notes, []string{
		cause, editor, owner,
		"delivery.toml: workflow delivery, step blocked" + withoutFor,
		"release.toml: workflow release, step blocked" + withoutFor,
		"substrate.toml: workflow substrate, step blocked" + withoutFor,
	}) {
		t.Fatalf("all is filled in, and check says %v %v", notes, err)
	}
	w.Edit("satelle.toml", `secrets = ["TOKEN"]`, "")
	w.Edit("satelle.toml", `"owner", "editor"`, "")
	w.Edit("satelle.toml", "ann =", "bo =")
	w.Edit("workflows/substrate.toml", `by = ["owner", "orchestrator"]`, `by = ["owner", "lawyer"]`)
	notes, err := factory.Check(w.Root)
	hosttest.Must(t, err)
	want := []string{
		cause, editor, owner,
		"delivery.toml: workflow delivery, step blocked" + withoutFor,
		"delivery.toml: workflow delivery, step pr uses secret TOKEN, and no repository in satelle.toml may use it",
		"release.toml: workflow release, step blocked" + withoutFor,
		"release.toml: workflow release, step find-cause is for ann, and people in satelle.toml names nobody who is that",
		"substrate.toml: workflow substrate, step blocked" + withoutFor,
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

func TestCheckNamesEachParkedStepThatDoesNotSayForWhomItsStoriesWait(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	named := func(notes []string) (found []string) {
		for _, note := range notes {
			if strings.Contains(note, "is parked and has no for") {
				found = append(found, note)
			}
		}
		return found
	}
	want := []string{
		"delivery.toml: workflow delivery, step blocked" + withoutFor,
		"release.toml: workflow release, step blocked" + withoutFor,
		"substrate.toml: workflow substrate, step blocked" + withoutFor,
	}
	notes, err := factory.Check(w.Root)
	hosttest.Must(t, err)
	if got := named(notes); !slices.Equal(got, want) {
		t.Errorf("check says\n%s", strings.Join(got, "\n"))
	}
	applied, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	hosttest.Must(t, err)
	if got := named(applied.Notes); !slices.Equal(got, want) {
		t.Errorf("the apply says\n%s", strings.Join(got, "\n"))
	}
	for flow, whom := range map[string]string{"delivery": engine.ForPerson, "release": engine.ForOrchestrator, "substrate": engine.ForHold} {
		w.Edit("workflows/"+flow+".toml", "park = true", "park = true\nfor = \""+whom+"\"")
	}
	notes, err = factory.Check(w.Root)
	hosttest.Must(t, err)
	if got := named(notes); len(got) != 0 {
		t.Errorf("each parked step says for whom, and check says\n%s", strings.Join(got, "\n"))
	}
}

func TestApplyRefusesToTakeAwayWhatAnItemUnderWayStillUses(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "a story", Repository: "factory"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Move("sto_2", "blocked", "", "stop", hosttest.Ann))
	w.Edit("workflows/delivery.toml", `agent = "coder"`, `agent = "writer"`)
	w.Edit("workflows/substrate.toml", `agent = "coder"`, `agent = "writer"`)
	w.Edit("agents.toml", "[agents.coder]", "[agents.builder]")
	w.Edit("satelle.toml", "[repositories.child]", "[repositories.kid]")
	w.Edit("satelle.toml", "[repositories.factory]", "[repositories.works]")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Rename them")
	_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	hosttest.Holds(t, err, "sto_1 has not ended and still uses agent coder, which agents.toml no longer holds")
	hosttest.Holds(t, err, "sto_1 has not ended and still uses repository child, which satelle.toml no longer holds")
	if strings.Contains(err.Error(), "sto_2") {
		t.Fatalf("a story that is stopped holds the change up: %v", err)
	}
	hosttest.Must(t, w.Book.Move("sto_1", "blocked", "", "stop", hosttest.Ann))
	w.ApplyNow()
}

const (
	losesCoder = "sto_1 has not ended and still uses agent coder, which agents.toml no longer holds"
	losesChild = "sto_1 has not ended and still uses repository child, which satelle.toml no longer holds"
)

func renamed(t *testing.T, root string, pairs ...string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, factory.Folder, "workflows", "*.toml"))
	hosttest.Must(t, err)
	for _, path := range append(files, filepath.Join(root, factory.Folder, factory.AgentsFile), filepath.Join(root, factory.Folder, factory.ConfigFile)) {
		data, err := os.ReadFile(path)
		hosttest.Must(t, err)
		hosttest.Write(t, path, strings.NewReplacer(pairs...).Replace(string(data)))
	}
}

func TestCheckNamesEachItemThatTheChangeWouldStrand(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	p := w.Story("sto_2", "factory")
	hosttest.Must(t, w.Book.Create("sto_3", engine.Created{Title: "a story", Repository: "factory", Workflow: "article"}, hosttest.Ann))
	if notes, err := factory.Strands(t.Context(), w.Root); err != nil || len(notes) != 0 {
		t.Fatalf("AC1: nothing is taken away, and it says %v %v", notes, err)
	}
	change := []string{`agent = "coder"`, `agent = "builder"`, "[agents.coder]", "[agents.builder]", "[repositories.child]", "[repositories.kid]"}
	renamed(t, p.Dir, change...)
	notes, err := factory.Strands(t.Context(), p.Dir)
	if err == nil || err.Error() != losesCoder+"\n"+losesChild {
		t.Errorf("AC1: in the worktree of a story it says %v", err)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "sto_2 has not ended and still uses agent coder, which agents.toml no longer holds; it brings this change") {
		t.Errorf("AC1: of the story that brings the change it says %q", notes)
	}
	renamed(t, w.Root, change...)
	_, checked := factory.Strands(t.Context(), w.Root)
	hosttest.Holds(t, checked, losesCoder+"\n"+losesChild+"\nsto_2 has not ended and still uses agent coder")
	if strings.Contains(checked.Error(), "sto_3") {
		t.Errorf("AC1: a story that uses neither is named: %v", checked)
	}
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Rename them")
	if _, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{}); err == nil || err.Error() != checked.Error() {
		t.Errorf("AC1: apply says %v and check says %v", err, checked)
	}
}

func TestCheckSaysWhereAMemberHasLessThanTheSettingsSay(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("satelle.toml", "[machine]\n", "[machine]\n[roles]\nuser = [\"ask\", \"follow\"]\nadmin = [\"see\", \"manage\"]\n[people]\nann = [\"admin\"]\nbo = [\"admin\"]\ncy = [\"user\"]\ndee = [\"admin\"]\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Describe the roles")
	w.ApplyNow()
	if notes, err := factory.Strands(t.Context(), w.Root); err != nil || len(notes) != 0 {
		t.Fatalf("nobody is a member, and it says %q %v", notes, err)
	}
	for name, role := range map[string]string{"bo": "user", "cy": "user", "dee": "admin"} {
		hosttest.Must(t, w.Book.Member(staff.Joined, staff.Membership{Who: name, Role: role, Maker: "ann"}, engine.Actor{Name: name, Kind: ledger.KindPerson}))
	}
	hosttest.Must(t, w.Book.Member(staff.Left, staff.Membership{Who: "dee", Was: "admin", Maker: "ann"}, hosttest.Ann))
	notes, err := factory.Strands(t.Context(), w.Root)
	want := []string{
		"people.bo says admin, and bo is a member as user: only what both give holds, which is follow",
		"people.dee says admin, and dee was taken out of the members: they have no right until they join again",
	}
	if err != nil || !slices.Equal(notes, want) {
		t.Errorf("it says %q %v, and not %q", notes, err, want)
	}
}

func TestCheckSaysWhenThereIsNoLedger(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	alone := t.TempDir()
	hosttest.Must(t, os.CopyFS(filepath.Join(alone, factory.Folder, "workflows"), os.DirFS(filepath.Join(w.Root, factory.Folder, "workflows"))))
	for _, name := range []string{factory.AgentsFile, factory.ConfigFile} {
		data, err := os.ReadFile(filepath.Join(w.Root, factory.Folder, name))
		hosttest.Must(t, err)
		hosttest.Write(t, filepath.Join(alone, factory.Folder, name), string(data))
	}
	t.Setenv("SATELLE_FACTORY", w.Root)
	notes, err := factory.Strands(t.Context(), alone)
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "no ledger is here, so it was not checked") {
		t.Fatalf("AC1: it says %q %v", notes, err)
	}
	if factory.Exists(filepath.Join(alone, factory.Folder, "runtime")) {
		t.Error("AC1: the folder was changed")
	}
	hosttest.Write(t, filepath.Join(alone, factory.Folder, "runtime", "ledger.db"), "this is no ledger")
	if notes, err := factory.Strands(t.Context(), alone); err == nil {
		t.Errorf("AC1: a ledger that cannot be read passes: %q", notes)
	}
}

func TestATaskBringsTheChangeOfWhatItCarries(t *testing.T) {
	testutil.Beside(t)
	state := engine.State{Items: map[string]*engine.Item{
		"tsk_1": {Carries: []engine.Carried{{Item: "sto_1"}, {Item: "sto_2"}}},
		"sto_1": {Revision: engine.Revision{Paths: []string{"README.md", ".satelle/agents.toml"}}},
		"sto_2": {Revision: engine.Revision{Paths: []string{"docs/.satelle/agents.toml", ".satellet"}}},
		"sto_3": {Revision: engine.Revision{Paths: []string{".satelle/agents.toml"}}},
	}}
	for id, want := range map[string][]string{"tsk_1": {"sto_1", "tsk_1"}, "sto_3": {"sto_3"}, "sto_9": nil, "": nil} {
		var got []string
		for name, is := range factory.Brings(state, id) {
			if is {
				got = append(got, name)
			}
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("AC3: the change of %q is brought by %v and not %v", id, got, want)
		}
	}
}

func TestApplyRefusesWhatChangedSinceTheCheck(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	renamed(t, w.Root, `agent = "coder"`, `agent = "builder"`, "[agents.coder]", "[agents.builder]")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Rename it")
	if notes, err := factory.Strands(t.Context(), w.Root); err != nil || len(notes) != 0 {
		t.Fatalf("AC4: no story is open, and check says %q %v", notes, err)
	}
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
	hosttest.Holds(t, err, losesCoder)
}

func TestWhatWasStrandedBeforeDoesNotHoldUpAnotherChange(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	renamed(t, w.Root, `agent = "coder"`, `agent = "builder"`, "[agents.coder]", "[agents.builder]")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Rename it")
	set, _, err := w.Load(t.Context(), hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
	hosttest.Must(t, err)
	_, err = w.Book.Apply(set, hosttest.Ann)
	hosttest.Must(t, err)
	w.Edit("workflows/factory.toml", "max = 5", "max = 4")
	if _, err := factory.Strands(t.Context(), w.Root); err != nil {
		t.Errorf("AC4: check says %v", err)
	}
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Change something else")
	w.ApplyNow()
}

func TestAnAppliedCommitThatCannotBeReadHidesNothing(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child"}, hosttest.Ann))
	set, _, err := w.Load(t.Context(), hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
	hosttest.Must(t, err)
	set.Source = strings.Repeat("0", 40)
	set.People = map[string][]string{"bo": nil}
	_, err = w.Book.Apply(set, hosttest.Ann)
	hosttest.Must(t, err)
	w.Edit("workflows/factory.toml", "max = 5", "max = 4")
	hosttest.Must(t, func() error { _, err := factory.Strands(t.Context(), w.Root); return err }())
	renamed(t, w.Root, `agent = "coder"`, `agent = "builder"`, "[agents.coder]", "[agents.builder]")
	_, err = factory.Strands(t.Context(), w.Root)
	hosttest.Holds(t, err, losesCoder)
}

func TestWhatRunsIsForItsOwnerAlone(t *testing.T) {
	w := hosttest.NewTrial(t)
	hosttest.Must(t, os.Chmod(w.Runtime(), 0o755))
	hosttest.Must(t, os.Chmod(w.Runtime("ledger.db"), 0o644))
	hosttest.Must(t, w.Close())
	f, err := host.Open(w.Root)
	hosttest.Must(t, err)
	w.Factory = f
	w.ApplyNow()
	w.Story("sto_1", "child")
	w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
	w.AskAgent(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: "s", Dir: w.Child, Prompt: "a prompt"}, nil)
	held, err := w.Lock()
	hosttest.Must(t, err)
	defer held.Close()
	if info, _ := os.Stat(w.Runtime()); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder is %o", info.Mode().Perm())
	}
	read := 0
	hosttest.Must(t, filepath.WalkDir(w.Runtime(), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d.Name() == "commits" || filepath.Dir(path) == w.Runtime("work") {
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
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	first, _ := w.Source()
	w.Edit("scripts/pr", "point pr-before", "echo new")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Change a script")
	w.ApplyNow()
	second, _ := w.Source()
	for commit, isNew := range map[string]bool{first: false, second: true} {
		dir, err := w.Substrate(t.Context(), commit)
		hosttest.Must(t, err)
		text, err := os.ReadFile(factory.ScriptIn(dir, "pr"))
		hosttest.Must(t, err)
		if strings.Contains(string(text), "echo new") != isNew {
			t.Fatalf("commit %s holds the wrong script", commit)
		}
	}
}

func TestTheFactoryIsFoundFromAnyFolderAndWorktreeOfIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	linked := filepath.Join(filepath.Dir(w.Root), "linked")
	hosttest.Git(t, w.Root, "worktree", "add", "--quiet", linked)
	for _, dir := range []string{w.Root, filepath.Join(w.Root, factory.Folder, "scripts"), linked} {
		if root, err := factory.Find(dir); err != nil || root != w.Root {
			t.Errorf("from %s it is %s, %v", dir, root, err)
		}
	}
	_, err := factory.Find(w.Child)
	hosttest.Holds(t, err, "is not in a factory")
}

func TestTheMachineTakesNoMoreThanItsLimitsAllow(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("agents.toml", "at_once = 2", "at_once = 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Set limits")
	w.ApplyNow()
	room := func(id, agent, want string, wantFull bool) {
		t.Helper()
		if got, full := w.Room(t.Context(), engine.Action{Item: id, Agent: agent}); got != want || full != wantFull {
			t.Errorf("%s: %q, %t and not %q, %t", id, got, full, want, wantFull)
		}
	}
	room("sto_1", "", "", false)
	w.Count("sto_1", 1)
	w.Count("sto_2", 1)
	room("sto_3", "", "this machine works on 2 of 2 items", true)
	room("sto_1", "", "", false)
	w.Count("sto_2", -1)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a story", Repository: "child", Workflow: "article"}, hosttest.Ann))
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Do(due[0], factory.Satelle, factory.Worker))
	room("sto_1", "writer", "", false)
	w.Edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Set another limit")
	w.ApplyNow()
	room("sto_3", "writer", "agent writer has 1 of 1 sessions open", false)
	room("sto_3", "reviewer", "", false)
}

func TestTheKeysOfTheLoadInTheFileOfTheMachineAreChecked(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	reads := func(load string) (*factory.OwnLimits, error) {
		hosttest.Write(t, file, "items = 3\n[load]\n"+load)
		return factory.ReadOwnLimits()
	}
	const waits = "down = \"1m\"\nup = \"2m\"\n"
	for load, want := range map[string]string{
		waits:                                    "machine.toml: load: it needs a limit",
		"cpu = 101\n" + waits:                    "machine.toml: load: the limit of cpu use is 101",
		"memory = -1\n" + waits:                  "machine.toml: load: the limit of free memory is -1",
		"pressure = { io = 200 }\n" + waits:      "machine.toml: load: the limit of io pressure is 200",
		"cpu = 80\nup = \"2m\"\n":                "machine.toml: load: it needs down and up",
		"cpu = 80\ndown = \"1m\"\nup = \"0s\"\n": "machine.toml: load: it needs down and up",
		"cpu = 80\ncolour = 1\n":                 "unknown key load.colour",
	} {
		_, err := reads(load)
		hosttest.Holds(t, err, want)
	}
	l, err := reads("cpu = 80\nmemory = 10\npressure = { cpu = 1, memory = 2, io = 3 }\n" + waits)
	want := factory.Limits{CPU: 80, Memory: 10, Pressure: factory.Pressure{CPU: 1, Memory: 2, IO: 3}, Down: engine.Duration(time.Minute), Up: engine.Duration(2 * time.Minute)}
	if err != nil || *l.Load != want {
		t.Errorf("%+v %v", l, err)
	}
}

func config(t *testing.T, text string) (factory.Config, error) {
	t.Helper()
	return configWith(t, text, "")
}

func configWith(t *testing.T, text, machines string) (factory.Config, error) {
	t.Helper()
	dir := t.TempDir()
	hosttest.Write(t, filepath.Join(dir, factory.ConfigFile), "name = \"trial\"\n"+text)
	hosttest.Write(t, filepath.Join(dir, factory.MachinesFile), machines)
	return factory.ConfigIn(dir)
}

func TestCheckTakesOnlyMinusOneOrAWholeNumberAsMaxStories(t *testing.T) {
	w := hosttest.NewTrial(t)
	for key, at := range map[string]string{"max_stories": "", "machines.nut.max_stories": "[machines.nut]\n"} {
		for value, good := range map[string]bool{"-1": true, "1": true, "7": true, "0": false, "-2": false, "1.5": false, "\"4\"": false, "true": false} {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), at+"max_stories = "+value+"\n")
			_, err := factory.Check(w.Root)
			if want := "machines.toml: " + key + " is " + strings.Trim(value, "\"") + ", and it is -1 or a whole number of at least 1"; good != (err == nil) || err != nil && err.Error() != want {
				t.Errorf("%s = %s: %v", key, value, err)
			}
		}
	}
}

func TestCheckTakesOnlyAWholeNumberOfAtLeastOneForHeavyGates(t *testing.T) {
	w := hosttest.NewTrial(t)
	for key, at := range map[string]string{"heavy_gates": "", "machines.nut.heavy_gates": "[machines.nut]\n"} {
		for value, good := range map[string]bool{"1": true, "7": true, "0": false, "-1": false, "1.5": false, "\"4\"": false} {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), at+"heavy_gates = "+value+"\n")
			_, err := factory.Check(w.Root)
			if want := "machines.toml: " + key + " is " + strings.Trim(value, "\"") + ", and it is a whole number of at least 1"; good != (err == nil) || err != nil && err.Error() != want {
				t.Errorf("%s = %s: %v", key, value, err)
			}
		}
	}
}

func TestCheckTakesOnlyAnAmountOfMemoryForARun(t *testing.T) {
	w := hosttest.NewTrial(t)
	for key, at := range map[string]string{"run_memory": "", "machines.nut.run_memory": "[machines.nut]\n"} {
		for value, good := range map[string]bool{`"512M"`: true, `"8G"`: true, `"1T"`: true, `"0G"`: false, `"-1G"`: false, `"1.5G"`: false, `"8"`: false, `"8g"`: false, `"8GB"`: false,
			`"G"`: false, `""`: false, `"9999999999T"`: false, "8": false, "true": false} {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), at+"run_memory = "+value+"\n")
			_, err := factory.Check(w.Root)
			if want := "machines.toml: " + key + " is " + value + `, and it is a whole number above 0 with M, G or T, such as "8G"`; good != (err == nil) || err != nil && err.Error() != want {
				t.Errorf("%s = %s: %v", key, value, err)
			}
		}
	}
}

func TestCheckTakesOnlyTheTypesOfAMachineAndOffOrNothingMeansBalanced(t *testing.T) {
	w := hosttest.NewTrial(t)
	const says = ", and it is server, balanced, off or an empty text"
	for key, c := range map[string]struct{ at, machine string }{"machine_type": {"", "another"}, "machines.nut.machine_type": {"[machines.nut]\n", "nut"}} {
		for value, want := range map[string]string{`"server"`: engine.Server, `"dedicated"`: engine.Server, `"balanced"`: engine.Balanced, `"off"`: engine.Balanced, `""`: engine.Balanced, `"fast"`: "", `"Dedicated"`: "", "true": "", "1": ""} {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), c.at+"machine_type = "+value+"\n")
			said, err := factory.Check(w.Root)
			if want == "" {
				if err == nil || err.Error() != "machines.toml: "+key+" is "+value+says {
					t.Errorf("%s = %s: %v", key, value, err)
				}
				continue
			}
			hosttest.Must(t, err)
			var old []string
			for _, note := range said {
				if strings.Contains(note, "write server") {
					old = append(old, note)
				}
			}
			if is := value == `"dedicated"`; is != (len(old) == 1) || len(old) > 1 || is && !strings.HasPrefix(old[0], "machines.toml: "+key+" says dedicated, ") {
				t.Errorf("of %s = %s check notes %q", key, value, old)
			}
			hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "--allow-empty", "-m", "Set a type")
			w.ApplyNow()
			if got := w.On(c.machine).Machine; got.Type != want || got.Limits != factory.LimitsOf(want) {
				t.Errorf("%s = %s makes %s a %s machine with the limits %+v", key, value, c.machine, got.Type, got.Limits)
			}
		}
	}
}

func TestCheckTakesOneOrMoreRolesForAMachine(t *testing.T) {
	w := hosttest.NewTrial(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "roles.toml"), strings.Replace(hosttest.RoleList, "\"small\"", "\"article\", \"delivery\", \"release\", \"substrate\"", 1))
	const at = "[machines.nut]\n"
	for key, want := range map[string]string{
		"can_run = [\"tester\"]\n":             "",
		"can_run = [\"tester\", \"worker\"]\n": "",
		"":                                     "",
		"can_run = []\n":                       "machines.toml: machines.nut.can_run is empty, and it names no role: leave it out for a machine that can run every role",
		"can_run = [\"testr\"]\n":              "machines.nut.can_run names \"testr\", which is not in the list can_run.roles of the workflows",
		"can_run = \"tester\"\n":               "machines.toml: ",
		"can_run = [1]\n":                      "machines.toml: ",
		"labels = [\"signer\"]\n":              "machines.toml: machines.nut.labels is not read any more, and can_run.roles takes its place: ",
		"labels = []\n":                        "machines.toml: machines.nut.labels is not read any more, and can_run.roles takes its place: ",
		"label_wait = \"1h\"\n":                "machines.toml: machines.nut.label_wait is not read any more, and can_run.roles takes its place: ",
	} {
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), at+key)
		if _, err := factory.Check(w.Root); (want == "") != (err == nil) || err != nil && !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v", key, err)
		}
	}
}

func TestCheckTakesAWorkflowThatAMachineLeavesOnlyWithATime(t *testing.T) {
	w := hosttest.NewTrial(t)
	const needs = "machines.toml: machines.nut.leaves.release needs a time above 0, such as 20m"
	for leaves, want := range map[string]string{
		"{ release = \"20m\", delivery = \"1d\" }": "",
		"[\"release\"]":          "machines.toml: machines.nut.leaves is not a table that gives each workflow a time, as in { release = \"20m\" }",
		"{}":                     "machines.toml: machines.nut.leaves is empty, and it names no workflow: leave it out for a machine that leaves none",
		"{ release = \"\" }":     needs,
		"{ release = \"0s\" }":   needs,
		"{ release = \"soon\" }": needs,
		"{ release = 20 }":       needs,
		"{ releases = \"20m\" }": "machines.nut.leaves names workflow \"releases\", which is not there",
	} {
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), "[machines.nut]\nleaves = "+leaves+"\n")
		if _, err := factory.Check(w.Root); (want == "") != (err == nil) || err != nil && err.Error() != want {
			t.Errorf("%s: %v, and not %q", leaves, err, want)
		}
	}
}

func TestTheKeysOfParallelHaveDefaultsAndAreChecked(t *testing.T) {
	for text, want := range map[string]string{
		"[parallel]\nlimit = -1\n":              "parallel.limit is -1",
		"[parallel]\nlimit = 6\nleast = 2\n":    "parallel.least is 2",
		"[parallel]\nlimit = 6\nwaiting = -1\n": "parallel.waiting is -1",
		"[parallel]\nleast = 2\n":               "parallel.least is 2",
		"[parallel]\nwaiting = -1\n":            "parallel.waiting is -1",
		"[parallel]\nlimit = 6\nmachines = 2\n": "unknown key parallel.machines",
	} {
		_, err := config(t, text)
		hosttest.Holds(t, err, want)
	}
	day := engine.Duration(24 * time.Hour)
	for text, want := range map[string]engine.Parallel{
		"[parallel]\nlimit = 6\n": {Limit: 6, History: 7 * day, Least: 5, Raise: day / 4, Waiting: 6},
		"[parallel]\nlimit = 6\nhistory = \"2d\"\nleast = 3\nraise = \"2h\"\nwaiting = 1\n": {Limit: 6, History: 2 * day, Least: 3, Raise: day / 12, Waiting: 1},
		"[parallel]\n": {History: 7 * day, Least: 5, Raise: day / 4},
		"[parallel]\nhistory = \"2d\"\nleast = 3\nraise = \"2h\"\nwaiting = 1\n": {History: 2 * day, Least: 3, Raise: day / 12, Waiting: 1},
	} {
		if c, err := config(t, text); err != nil || *c.Parallel != want {
			t.Errorf("AC7: %+v %v", c.Parallel, err)
		}
	}
}

func TestTheHardLimitHoldsEachMachineDown(t *testing.T) {
	const limit = "[parallel]\nlimit = 6\n"
	for _, c := range []struct {
		text    string
		stories int
		most    int
		dynamic bool
	}{
		{limit, 0, 6, true},
		{limit, 2, 2, false},
		{limit, 9, 6, false},
		{"", 9, 9, false},
		{"", 0, 0, true},
	} {
		machines := ""
		if c.stories != 0 {
			machines = fmt.Sprintf("max_stories = %d\n", c.stories)
		}
		got, err := configWith(t, c.text, machines)
		if m := got.Machine; err != nil || m.Most != c.most || m.Dynamic != c.dynamic || m.Limits != factory.LimitsOf(engine.Balanced) {
			t.Errorf("%q with %q gives %d stories, dynamic %t, and %+v: %v", c.text, machines, m.Most, m.Dynamic, m.Limits, err)
		}
	}
}

func TestWorkGoesOnWhenTheNumberFallsAndOneItemCanAlwaysRun(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.ApplyNow()
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	w.Begin("sto_1", factory.Worker)
	w.Begin("sto_2", factory.Worker)
	start := time.Now()
	for i := range 6 {
		hosttest.Stat(t, 100*i, 0)
		hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
	}
	room := func(id string) string {
		why, _ := w.Room(t.Context(), engine.Action{Item: id, Step: "first"})
		return why
	}
	if got := room("sto_3"); got != "this machine works on 2 of 1 items" {
		t.Errorf("a third item: %q", got)
	}
	if one, two := room("sto_1"), room("sto_2"); one != "" || two != "" {
		t.Errorf("work that runs is held up: %q, %q", one, two)
	}
	if held := w.Held()[factory.Worker]; len(held) != 2 {
		t.Errorf("work was stopped: %+v", held)
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Lapse(id, factory.Worker, "it is over", factory.Satelle))
	}
	if got := room("sto_3"); got != "" {
		t.Errorf("with nothing running and under full load: %q", got)
	}
}

func TestASecondItemWaitsForAFullGroup(t *testing.T) {
	w := hosttest.NewSmall(t)
	path := filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml")
	hosttest.Write(t, path, "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n[[workflows.rule]]\nworkflow = \"small\"\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Limit a group")
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
	a := w.Begin("sto_1", factory.Worker)
	const full = "group heavy has 1 of 1 items on this machine"
	room := func(id, step, want string) {
		t.Helper()
		if got, full := w.Room(t.Context(), engine.Action{Item: id, Step: step}); got != want || full {
			t.Errorf("%s at %s: %q, %t and not %q", id, step, got, full, want)
		}
	}
	room("sto_2", "first", full)
	room("sto_2", "last", "")
	room("sto_1", "first", "")
	w.Count("sto_2", 1)
	room("sto_2", "first", full)
	other := engine.Action{Item: "sto_2", Step: "first"}
	if got, _ := w.Crowded(t.Context(), other, w.Held()["host 2"], w.Held()["host 2"], "it", 2); got != "" {
		t.Errorf("another host is held to the count of this one: %q", got)
	}
	if got, _ := w.Crowded(t.Context(), other, map[string][]engine.Action{"sto_1": {a}}, map[string][]engine.Action{"sto_1": {a}}, "it", 2); got != "group heavy has 1 of 1 items on it" {
		t.Errorf("another host that is full: %q", got)
	}
}

func TestApplyRecordsTheNamesOfTheRepositories(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		if got := applied.Sets[applied.Current].Repositories; !slices.Equal(got, []string{"child", "factory"}) {
			t.Errorf("AC1: the ledger names the repositories %v", got)
		}
	})
}

func TestApplyRecordsWhichRepositoryIsTheFactoryItself(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct {
		path func(w *hosttest.Trial) string
		want []string
	}{
		"a dot":              {func(*hosttest.Trial) string { return "." }, []string{"factory"}},
		"the whole path":     {func(w *hosttest.Trial) string { return w.Root }, []string{"factory"}},
		"a link to it":       {func(w *hosttest.Trial) string { return filepath.Join(filepath.Dir(w.Root), "link") }, []string{"factory"}},
		"another repository": {func(*hosttest.Trial) string { return "../child" }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewTrial(t)
			hosttest.Must(t, os.Symlink(w.Root, filepath.Join(filepath.Dir(w.Root), "link")))
			w.Edit(factory.ConfigFile, `path = "."`, fmt.Sprintf("path = %q", c.path(w)))
			hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "--allow-empty", "-m", "Path")
			w.ApplyNow()
			w.Book.View(func(applied engine.Applied, _ engine.State) {
				if got := applied.Sets[applied.Current].Own; !slices.Equal(got, c.want) {
					t.Errorf("the ledger names %q as the factory itself, and not %q", got, c.want)
				}
			})
		})
	}
}

func TestTheGraceIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": time.Minute, "prime_grace = \"5m\"\n": 5 * time.Minute, "prime_grace = \"0s\"\n": 0} {
		w := hosttest.NewTrial(t)
		w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\n"+text)
		hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "--allow-empty", "-m", "Grace")
		w.ApplyNow()
		if c, err := w.Config(t.Context()); err != nil || c.Machine.Grace() != want {
			t.Errorf("AC2: with %q the grace is %s: %v", text, c.Machine.Grace(), err)
		}
	}
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\nprime_grace = \"-1m\"\n")
	_, err := factory.ConfigIn(filepath.Join(w.Root, factory.Folder))
	hosttest.Holds(t, err, "is not a length of time")
}

func TestHowLongWorkIsKeptIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": 5 * time.Minute, "work_grace = \"2m\"\n": 2 * time.Minute, "work_grace = \"0s\"\n": 0} {
		if c, err := config(t, "[machine]\n"+text); err != nil || c.Machine.WorkGraceTime() != want {
			t.Errorf("with %q work is kept for %s: %v", text, c.Machine.WorkGraceTime(), err)
		}
	}
	_, err := config(t, "[machine]\nwork_grace = \"-1m\"\n")
	hosttest.Holds(t, err, "is not a length of time")
}

func TestHowLongWorkWaitsToBeBroughtOverIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": 30 * time.Minute, "push_wait = \"3h\"\n": 3 * time.Hour, "push_wait = \"0s\"\n": 2 * time.Minute} {
		if c, err := config(t, "[machine]\n"+text); err != nil || c.Machine.PushWaits() != want {
			t.Errorf("with %q work waits for %s: %v", text, c.Machine.PushWaits(), err)
		}
	}
	_, err := config(t, "[machine]\npush_wait = \"-1m\"\n")
	hosttest.Holds(t, err, "is not a length of time")
}

func TestWhenAStandstillIsSaidIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": 5 * time.Minute, "quiet_after = \"10m\"\n": 10 * time.Minute} {
		if c, err := config(t, "[machine]\n"+text); err != nil || c.Machine.QuietFor() != want {
			t.Errorf("with %q a standstill is said after %s: %v", text, c.Machine.QuietFor(), err)
		}
	}
	for text, want := range map[string]string{"0s": "machine.quiet_after is 0", "-1m": "is not a length of time"} {
		_, err := config(t, "[machine]\nquiet_after = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
}

func TestHowLongTheSessionsOfARunAreKeptIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": 7 * 24 * time.Hour, "sessions_kept = \"2d\"\n": 48 * time.Hour, "sessions_kept = \"1h\"\n": time.Hour} {
		if c, err := config(t, "[machine]\n"+text); err != nil || c.Machine.SessionsKeptFor() != want {
			t.Errorf("with %q what a session left is kept for %s: %v", text, c.Machine.SessionsKeptFor(), err)
		}
	}
	for text, want := range map[string]string{"59m": "machine.sessions_kept is 59m", "-1m": "is not a length of time"} {
		_, err := config(t, "[machine]\nsessions_kept = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
}

func TestHowLongNothingMayStartIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	for text, want := range map[string]time.Duration{"": 5 * time.Minute, "standstill_after = \"10m\"\n": 10 * time.Minute} {
		if c, err := config(t, "[machine]\n"+text); err != nil || c.Machine.StandstillFor() != want {
			t.Errorf("with %q a standstill is raised after %s: %v", text, c.Machine.StandstillFor(), err)
		}
	}
	for text, want := range map[string]string{"0s": "machine.standstill_after is 0", "-1m": "is not a length of time"} {
		_, err := config(t, "[machine]\nstandstill_after = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
}

func TestHowLongWorkMayBeWithoutAPlaceIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	if c, err := config(t, "[machine]\n"); err != nil || c.Machine.RoomAfter != nil {
		t.Errorf("without the key it is %v: %v", c.Machine.RoomAfter, err)
	}
	if c, err := config(t, "[machine]\nroom_after = \"15m\"\n"); err != nil || c.Machine.RoomAfter == nil || time.Duration(*c.Machine.RoomAfter) != 15*time.Minute {
		t.Errorf("with 15m it is %v: %v", c.Machine.RoomAfter, err)
	}
	for text, want := range map[string]string{"0s": "machine.room_after is 0", "-1m": "is not a length of time"} {
		_, err := config(t, "[machine]\nroom_after = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
}

func TestHowLongASessionCountsAsThereIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	const machine = "[machine]\nitems = 1\n"
	if c, err := config(t, machine); err != nil || c.Session.GoneAfter != nil {
		t.Errorf("without the key it is %v: %v", c.Session.GoneAfter, err)
	}
	if c, err := config(t, machine+"[session]\ngone_after = \"15m\"\n"); err != nil || c.Session.GoneAfter == nil || time.Duration(*c.Session.GoneAfter) != 15*time.Minute {
		t.Errorf("with 15m it is %v: %v", c.Session.GoneAfter, err)
	}
	for text, want := range map[string]string{"0s": "session.gone_after is 0s, and it is at least 1m", "59s": "session.gone_after is 59s, and it is at least 1m", "-1m": "is not a length of time"} {
		_, err := config(t, machine+"[session]\ngone_after = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
}

func TestHowLongWhatWaitsIsLeftToASessionIsASettingOfTheFactory(t *testing.T) {
	testutil.Beside(t)
	const machine = "[machine]\nitems = 1\n"
	if c, err := config(t, machine); err != nil || c.Session.YieldsAfter != nil {
		t.Errorf("without the key it is %v: %v", c.Session.YieldsAfter, err)
	}
	for text, want := range map[string]string{"0s": "session.yields_after is 0", "-1m": "is not a length of time"} {
		_, err := config(t, machine+"[session]\nyields_after = \""+text+"\"\n")
		hosttest.Holds(t, err, want)
	}
	w := hosttest.NewTrial(t)
	w.Edit("workflows/delivery.toml", "[steps.code]\n", "[steps.code]\nprime = true\norchestrates = true\n")
	dir := filepath.Join(w.Root, factory.Folder)
	_, _, err := factory.LoadIn(dir)
	hosttest.Holds(t, err, "without session.gone_after nobody knows whether a session is there")
	w.Edit(factory.ConfigFile, "[machine]\n", "[session]\ngone_after = \"15m\"\nyields_after = \"2h\"\n[machine]\n")
	set, _, err := factory.LoadIn(dir)
	hosttest.Must(t, err)
	if in := set.StandIn; in == nil || *in != (engine.StandIn{GoneAfter: engine.Duration(15 * time.Minute), YieldsAfter: engine.Duration(2 * time.Hour)}) {
		t.Errorf("the factory goes by %+v", in)
	}
}

func TestAPermitIsOnePlainSentence(t *testing.T) {
	const machine = "[machine]\n[permits]\n"
	for text, want := range map[string]string{
		`one = " "`:                                  "permits.one is blank",
		`one = "Read this.\nAnd that."`:              "permits.one is not one plain sentence",
		`one = "Read \u001b[8mall\u001b[0m"`:         "permits.one is not one plain sentence",
		`one = "Read \u202Ethis"`:                    "permits.one is not one plain sentence",
		`one = "$defaults"`:                          "permits.one is $defaults",
		"one = \"Read this.\"\ntwo = \"Read this.\"": "permits.two says the same as permits.one",
	} {
		_, err := config(t, machine+text+"\n")
		hosttest.Holds(t, err, want)
	}
	if c, err := config(t, machine+"one = \"Reading the café's service is allowed.\"\n"); err != nil || c.Permits["one"] != "Reading the café's service is allowed." {
		t.Errorf("%+v %v", c.Permits, err)
	}
}

func TestAMachineIsGivenAShortName(t *testing.T) {
	name, err := os.Hostname()
	hosttest.Must(t, err)
	for file, set := range map[string]func(w *hosttest.Trial){
		factory.ConfigFile: func(w *hosttest.Trial) {
			hosttest.Must(t, os.Remove(filepath.Join(w.Root, factory.Folder, factory.MachinesFile)))
			w.Edit(factory.ConfigFile, "[machine]\n", fmt.Sprintf("[machines]\n%q = \"desk\"\nelsewhere = \"far\"\n[machine]\n", name))
		},
		factory.MachinesFile: func(w *hosttest.Trial) {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), fmt.Sprintf("[machines.%q]\nalias = \"desk\"\n[machines.elsewhere]\nalias = \"far\"\n[machines.bare]\n", name))
		},
	} {
		t.Run(file, func(t *testing.T) {
			w := hosttest.NewTrial(t)
			said := func() string { return cloud.Host{Offer: w.Offer(t.Context())}.Given() }
			w.ApplyNow()
			if got := said(); got != "" {
				t.Errorf("without a short name the machine says %q", got)
			}
			set(w)
			if got := said(); got != "" {
				t.Errorf("a name that is not committed is in force: %q", got)
			}
			hosttest.Git(t, w.Root, "add", "--all")
			hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Names")
			if got := said(); got != "" {
				t.Errorf("a name that is not applied is in force: %q", got)
			}
			w.ApplyNow()
			if c, err := w.Config(t.Context()); err != nil || len(c.Machines) != 2 || c.Machines[name] != "desk" || c.Machines["elsewhere"] != "far" {
				t.Errorf("the names are %v: %v", c.Machines, err)
			}
			if got := said(); got != "desk" {
				t.Errorf("a machine that offers nothing else says %q", got)
			}
			w.Role.Know([]cloud.Host{{ID: 1, Machine: name}, {ID: 2, Machine: "elsewhere", This: true}})
			if got := said(); got != "far" {
				t.Errorf("the machine that the hub calls elsewhere says %q", got)
			}
			w.Role.Know([]cloud.Host{{ID: 2, Machine: "another", This: true}})
			if got := said(); got != "" {
				t.Errorf("a machine that is given no name says %q", got)
			}
		})
	}
}

func TestCheckRefusesAShortNameThatIsGivenTwice(t *testing.T) {
	for text, want := range map[string]string{
		"b = \"home\"\na = \"home\"": `satelle.toml: machines.a and machines.b have the same short name "home"`,
		`a = ""`:                     "machines.a is \"\"",
		`a = "x@y"`:                  "machines.a is \"x@y\"",
		`a = "my box"`:               "machines.a is \"my box\"",
	} {
		w := hosttest.NewTrial(t)
		hosttest.Must(t, os.Remove(filepath.Join(w.Root, factory.Folder, factory.MachinesFile)))
		w.Edit(factory.ConfigFile, "[machine]\n", "[machines]\n"+text+"\n[machine]\n")
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
	}
	for text, want := range map[string]string{
		"[machines.b]\nalias = \"home\"\n[machines.a]\nalias = \"home\"": `machines.toml: machines.a and machines.b have the same short name "home"`,
		"[machines.a]\nalias = \"\"":                                     `machines.toml: machines.a is ""`,
		"[machines.a]\nalias = \"x@y\"":                                  `machines.toml: machines.a is "x@y"`,
		"[machines.a]\nalias = \"my box\"":                               `machines.toml: machines.a is "my box"`,
		"[machines.a]\ncolour = 1":                                       "machines.toml: unknown key machines.a.colour",
	} {
		w := hosttest.NewTrial(t)
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), text+"\n")
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
	}
}

func TestCheckRefusesMachinesInBothFilesAndSaysWhichToKeep(t *testing.T) {
	w := hosttest.NewTrial(t)
	const table = "[machines]\na = \"home\"\n"
	w.Edit(factory.ConfigFile, "[machine]\n", table+"[machine]\n")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.MachinesFile), "[machines.b]\nalias = \"desk\"\n")
	_, err := factory.Check(w.Root)
	hosttest.Holds(t, err, "satelle.toml has the table machines, and machines.toml is there too: keep machines.toml, and take the table out of satelle.toml")
	w.Edit(factory.ConfigFile, table, "")
	if _, err := factory.Check(w.Root); err != nil {
		t.Errorf("with the file alone: %v", err)
	}
}

func TestAFactoryThatStillHasRemotesIsToldSoAndGoesOn(t *testing.T) {
	testutil.Beside(t)
	const instead = " has no effect: a pool of machines is named in the table pool"
	for what, c := range map[string]struct {
		file, table bool
		want        []string
	}{
		"the file":  {true, false, []string{factory.RemotesFile + instead}},
		"the table": {false, true, []string{factory.ConfigFile + ": remotes" + instead}},
		"both":      {true, true, []string{factory.RemotesFile + instead, factory.ConfigFile + ": remotes" + instead}},
	} {
		w := hosttest.NewSmall(t)
		old := hosttest.OldRemotes + "key = \"GONE\"\nsecrets = [\"GONE\"]\nby = [\"nobody\"]\n"
		if c.file {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.RemotesFile), old)
		}
		if c.table {
			w.Edit(factory.ConfigFile, "[machine]", old+"[machine]")
		}
		notes, err := factory.Check(w.Root)
		if err != nil {
			t.Fatalf("with %s: %v", what, err)
		}
		for _, want := range c.want {
			if !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, want) }) {
				t.Errorf("with %s check does not say %q: %q", what, want, notes)
			}
		}
		if told := slices.DeleteFunc(notes, func(n string) bool { return !strings.Contains(n, instead) }); len(told) != len(c.want) {
			t.Errorf("with %s check says %q", what, told)
		}
		w.Put(nil)
		if _, err := w.Config(t.Context()); err != nil {
			t.Errorf("with %s, once it is applied: %v", what, err)
		}
	}
}

func TestAConfigReadAgainIsNotChangedByItsReader(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "[repositories.child]", "[secrets.KEY]\ncommand = \"key\"\n[repositories.child]")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "key"), "#!/bin/sh\necho value\n")
	hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "key"), 0o755))
	hosttest.Git(t, w.Root, "add", "--all")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "A secret")
	w.ApplyNow()
	source := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
	read := func() (string, factory.Config, map[string]factory.Agent) {
		t.Helper()
		c, err := w.ConfigAt(t.Context(), source)
		hosttest.Must(t, err)
		agents, err := w.AgentsAt(t.Context(), source)
		hosttest.Must(t, err)
		return fmt.Sprintf("%+v %+v %+v", c.Repositories, c.Secrets, agents), c, agents
	}
	first, c, agents := read()
	c.Repositories["child"] = factory.Repository{Path: "/elsewhere"}
	c.Secrets["KEY"] = factory.Secret{Command: "another"}
	agents["coder"] = factory.Agent{Program: "another"}
	delete(c.Repositories, "factory")
	if again, _, _ := read(); again != first {
		t.Errorf("the next reader gets\n%s\nand not\n%s", again, first)
	}
	file := filepath.Join(w.Runtime("commits", source), factory.ConfigFile)
	text, err := os.ReadFile(file)
	hosttest.Must(t, err)
	hosttest.Write(t, file, strings.Replace(string(text), "branch = \"main\"", "branch = \"another\"", 1))
	if _, c, _ := read(); c.Repositories["child"].Branch != "another" {
		t.Errorf("after the file was written again it is read as %+v", c.Repositories["child"])
	}
}

func TestTheSourceOfAFactoryIsNamedWhole(t *testing.T) {
	testutil.Beside(t)
	commit := strings.Repeat("0123456789", 4)
	whole := "[from]\nsource = \"../shop\"\nfolder = \"factories/small\"\ncommit = \"" + commit + "\"\n"
	c, err := config(t, whole)
	hosttest.Must(t, err)
	if want := (factory.Origin{Source: "../shop", Folder: "factories/small", Commit: commit}); c.From == nil || *c.From != want {
		t.Errorf("it is %+v and not %+v", c.From, want)
	}
	for _, x := range []struct{ from, to, reason string }{
		{"source = \"../shop\"\n", "", "it needs both source and commit"},
		{"commit = \"" + commit + "\"\n", "", "it needs both source and commit"},
		{commit, "main", `commit is "main"`},
		{commit, commit[:12], "the whole ID of a commit"},
		{"factories/small", "../small", "leads out of the source"},
		{"../shop", "https://ann:hush@git.example.com/a.git", "the address of the source holds a sign-in"},
	} {
		_, err := config(t, strings.Replace(whole, x.from, x.to, 1))
		hosttest.Holds(t, err, "satelle.toml: from: ")
		hosttest.Holds(t, err, x.reason)
		if strings.Contains(err.Error(), "hush") {
			t.Errorf("the sign-in is printed: %v", err)
		}
	}
}
