package host

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const roleList = "[can_run.roles]\norchestrator = []\ntester = []\nworker = [\"small\"]\n"

const roleTable = "[can_run.roles]\norchestrator = []\nscribe = [\"small\"]\nsmith = [\"tidy\"]\n"

func workOf(id, workflow string) map[string]engine.Action {
	step := engine.Action{Item: id, Workflow: workflow, Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	lightStep, lightGate, ask := step, gate, check
	lightStep.NoPlace, lightGate.NoPlace, ask.NoPlace, ask.Kind = true, true, true, engine.KindAsk
	return map[string]engine.Action{"a step": step, "a gate": gate, "a look for an answer": check, "the script ask": ask, "a step without a place": lightStep, "a gate without a place": lightGate}
}

func TestAMachineGetsTheWorkOfTheWorkflowsOfItsRoles(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": roleTable + onlyRule, "workflows/tidy.toml": strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
		machinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"scribe\"]\n[machines.barn]\ncan_run = [\"smith\"]\n"})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	goes := func(when, workflow, want, because string) {
		t.Helper()
		for what, a := range workOf("sto_1", workflow) {
			w.goes(when+": "+what+" of "+workflow, a, want, because)
		}
	}
	says := func(roles ...string) offer { return offer{Items: 9, CanRun: roles} }

	w.joinedBy(map[string]offer{"attic": says(), "barn": says()})
	goes("roles from the file", "small", "host 2", "")
	goes("roles from the file", "tidy", "host 3", "")
	w.joinedBy(map[string]offer{"attic": says("smith")})
	goes("the file before what the machine said", "tidy", "", "m1: it can run lead, and workflow tidy is for smith; m2: it can run scribe, and workflow tidy is for smith")
	w.joinedBy(map[string]offer{"box": says("smith")})
	goes("a role from the start", "tidy", "host 2", "")
	goes("a role from the start", "small", "", "m2: it can run smith, and workflow small is for scribe")
	w.joinedBy(map[string]offer{"box": says("scribe", "smith")})
	goes("both roles", "small", "host 2", "")
	goes("both roles", "tidy", "host 2", "")
	w.joinedBy(map[string]offer{"box": says()})
	goes("no role", "small", "host 2", "")
	goes("no role", "tidy", "host 2", "")
	w.joinedBy(map[string]offer{"box": says("scribe", "smth")})
	goes("a role that is not listed", "small", "", "m2: SATELLE_CAN_RUN names role smth, which the workflows do not list")

	by := engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	w.joinedBy(map[string]offer{"attic": says(), "barn": says(), "box": says()})
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
	}))
	_, err := w.StartSchedule("tidy", "attic", by)
	holds(t, err, "no run of schedule tidy starts: attic: it can run scribe, and workflow tidy is for smith")
	ids, err := w.StartSchedule("tidy", "", by)
	must(t, err)
	var on []string
	for _, id := range ids {
		on = append(on, w.runOf(id).Machine)
	}
	if !slices.Equal(on, []string{"host 3", "host 4"}) {
		t.Errorf("a schedule for each machine runs on %q", on)
	}
	for who, want := range map[string]bool{"host 1": false, "host 2": false, "host 3": true, "host 4": true} {
		if got := w.runsSchedule("tidy", who); got != want {
			t.Errorf("%s has a run of its own when the time comes: %v", who, got)
		}
	}
	now, err := w.Status(t.Context())
	must(t, err)
	on = nil
	for _, s := range now.Schedules {
		on = append(on, s.Machine)
	}
	if !slices.Equal(on, []string{"barn", "box"}) {
		t.Errorf("status lists the schedule for %q", on)
	}

	w.allSent()
	w.sets("attic", "max_stories=0")
	w.sets("barn", "max_stories=0")
	_, err = w.StartSchedule("tidy", "attic", by)
	holds(t, err, "no run of schedule tidy starts: attic: it can run scribe, and workflow tidy is for smith")
	if w.runsSchedule("tidy", "host 2") {
		t.Error("a machine that takes nothing new has a run of a workflow that its role lacks")
	}
	for what, a := range workOf(ids[0], "tidy") {
		w.goes("with nothing new: "+what+" of its own task", a, "host 3", "")
	}
	w.edit(machinesFile, "can_run = [\"smith\"]", "can_run = [\"scribe\"]")
	w.put(nil)
	for what, a := range workOf(ids[0], "tidy") {
		w.goes("with nothing new and without the role: "+what+" of its own task", a, "", "it can run scribe, and workflow tidy is for smith")
	}
	w.sets("attic", "max_stories=")
	w.sets("barn", "max_stories=")

	w.put(map[string]string{"workflows/rules.toml": onlyRule, machinesFile: "max_stories = 9\n"})
	w.joinedBy(map[string]offer{"box": {Items: 90}})
	w.goes("a step in a factory without a table", workOf("sto_1", "small")["a step"], "host 2", "")
	w.joinedBy(map[string]offer{"box": {Items: 90, CanRun: []string{"smth"}}})
	w.goes("a step beside a machine that names a role in a factory without a table", workOf("sto_1", "small")["a step"], "host 1", "")

	for table, others := range map[string][]string{"lead": {"lead", "orchestrator"}, "orchestrator": {"lead"}} {
		w.put(map[string]string{"workflows/rules.toml": "[can_run.roles]\n" + table + " = [\"small\"]\nscribe = []\nsmith = [\"tidy\"]\n" + onlyRule,
			machinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"scribe\"]\n[machines.attic]\ncan_run = [\"lead\"]\n"})
		leads := map[string]offer{"attic from the file": says()}
		for _, word := range others {
			leads["box that said "+word] = says(word)
		}
		for name, said := range leads {
			machine, _, _ := strings.Cut(name, " ")
			w.joinedBy(map[string]offer{machine: said})
			goes(table+" in the table, "+name, "small", "host 2", "")
			goes(table+" in the table, "+name, "tidy", "", "m2: it can run lead, and workflow tidy is for smith")
		}
	}
}

const gatesOfSmall = "[gates.seen]\ncommand = \"small\"\n[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule

func TestAGateThatARoleListsGoesOnlyToAMachineWithThatRole(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	lists := func(gates string) {
		t.Helper()
		w.put(map[string]string{"workflows/small.toml": strings.Replace(oneStep, "pass", "gates = [\"seen\", \"asked\"]\npass", 1),
			"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\ntester = [" + gates + "]\n" + gatesOfSmall,
			machinesFile:           "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"worker\"]\n[machines.barn]\ncan_run = [\"tester\"]\n"})
	}
	lists("{ gate = \"seen\" }")
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	work := workOf("sto_1", "small")
	free := offer{Items: 9}

	w.joinedBy(map[string]offer{"attic": free, "barn": free})
	w.goes("beside both the step", work["a step"], "host 2", "")
	w.goes("beside both the gate that no role lists", work["a look for an answer"], "host 2", "")
	w.goes("beside both the script ask of that gate", work["the script ask"], "host 2", "")
	w.goes("beside both the listed gate", work["a gate"], "host 3", "")
	w.joinedBy(map[string]offer{"attic": free})
	w.goes("beside a machine for the workflow the listed gate", work["a gate"], "", "m2: it can run worker, and gate seen is for tester")
	w.joinedBy(map[string]offer{"barn": free})
	w.goes("beside a machine for the gate that gate", work["a gate"], "host 2", "")
	w.goes("beside a machine for the gate the step", work["a step"], "", "m2: it can run tester, and workflow small is for worker")
	w.goes("beside a machine for the gate another gate", work["a look for an answer"], "", "m2: it can run tester, and workflow small is for worker")
	w.joinedBy(map[string]offer{"box": free})
	for what, a := range work {
		w.goes("beside a machine without roles "+what, a, "host 2", "")
	}

	lists("{ gate = \"seen\" }, { gate = \"asked\" }")
	w.joinedBy(map[string]offer{"attic": free})
	w.goes("beside a machine for the workflow the look for an answer of a listed gate", work["a look for an answer"], "", "m2: it can run worker, and gate asked is for tester")
	w.joinedBy(map[string]offer{"attic": free, "barn": free})
	w.goes("beside both the look for an answer of a listed gate", work["a look for an answer"], "host 3", "")
	w.goes("beside both the script ask of a listed gate", work["the script ask"], "host 3", "")
}

func TestSessionsOfAnItemWithoutARepositoryGoByTheRoles(t *testing.T) {
	t.Parallel()
	const (
		table  = "[can_run.roles]\norchestrator = []\nforger = [\"small\"]\njudge = [{ gate = \"seen\" }]\nother = [\"other\"]\n"
		gates  = "[gates.seen]\nreview = \"do\"\nagents = [\"coder\"]\n[gates.free]\nreview = \"do\"\nagents = [\"coder\"]\n" + onlyRule
		noRole = "it has no roles, and a session of workflow small goes here only to a machine with a role for it"
	)
	w := newSmall(t)
	lists := func(table string) {
		t.Helper()
		w.put(agentWork("workflows/small.toml", strings.Replace(works, "pass", "gates = [\"seen\", \"free\"]\npass", 1),
			"workflows/other.toml", strings.Replace(works, "\"small\"", "\"other\"", 1), "workflows/rules.toml", table+gates, machinesFile, "max_stories = 9\n"))
	}
	lists(table)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository"}, ann))
	source, err := w.source()
	must(t, err)
	agents, err := w.agentsAt(t.Context(), source)
	must(t, err)
	must(t, w.heard("coder", agents["coder"], engine.Report{Verdict: engine.Passed}))
	w.holdsAll(agentOf("coder"))
	step := engine.Action{Item: "sto_bare", Workflow: "small", Step: "first", Kind: engine.KindAgent, Agent: "coder"}
	seen := step
	seen.Kind, seen.Gate = engine.KindCold, "seen"
	free, look := seen, seen
	free.Gate, look.Gate, look.Item, look.Look = "free", "free", "sto_1", &engine.Looking{}
	all := map[string]engine.Action{"the step": step, "the listed gate": seen, "the other gate": free, "the look": look}
	says := func(roles ...string) offer {
		return offer{Items: 9, CanRun: roles, Has: []string{agentOf("coder")}, Sessions: true}
	}
	among := func(lead []string, others map[string]offer) {
		w.begun.CanRun = lead
		w.joinedBy(others)
	}
	leads := []string{engine.Orchestrator}

	among(leads, map[string]offer{"attic": says("forger")})
	w.goes("without a git remote the step", step, "", "m2: the factory has no git remote that brings the files of an item with no repository to it")
	w.goes("without a git remote the look at a story with one", look, "host 2", "")
	w.published()
	earlier := says("forger")
	earlier.Sessions = false
	among(leads, map[string]offer{"attic": earlier})
	for what, a := range all {
		w.goes("beside an earlier release "+what, a, "", "")
	}
	w.goes("beside an earlier release the step", step, "", "m2: its satelle does not take such a session yet, and has to be updated")

	among(leads, map[string]offer{"attic": says("forger"), "barn": says("judge"), "cave": says("other")})
	for what, a := range all {
		want := "host 2"
		if a.Gate == "seen" {
			want = "host 3"
		}
		w.goes("beside each role "+what, a, want, "")
	}
	among(leads, map[string]offer{"cave": says("other")})
	for what, a := range all {
		w.goes("beside another role "+what, a, "", "m2: it can run other, and ")
	}
	among(leads, map[string]offer{"box": says()})
	for what, a := range all {
		w.goes("beside a machine without roles "+what, a, "", "")
	}
	w.goes("beside a machine without roles the step", step, "", "m2: "+noRole)
	among(leads, map[string]offer{"attic": says(), "barn": says("forger")})
	w.goes("beside a machine without roles and one with the role", step, "host 3", "")
	among([]string{engine.Orchestrator, "other"}, map[string]offer{"attic": says("forger")})
	w.goes("under a lead with other work of an agent", step, "host 2", "")
	among([]string{engine.Orchestrator, "forger"}, map[string]offer{"cave": says("other")})
	w.goes("under a lead with the role", step, "host 1", "")

	stays := func(when, who string) {
		t.Helper()
		for what, a := range all {
			w.goes(when+" "+what, a, who, "")
		}
	}
	among(nil, map[string]offer{"attic": says("forger", "judge")})
	stays("under a lead without roles", "host 1")
	w.begun.CanRun = []string{engine.Orchestrator, "other"}
	w.role.know(nil)
	stays("on one machine with other work of an agent", w.me())
	w.begun.CanRun = nil
	stays("on one machine without roles", w.me())
	lists("")
	among(nil, map[string]offer{"attic": says()})
	stays("in a factory without a table", "host 1")
}

func TestThePrimeDoesWhatOnlyItMayDoWhateverItsRolesAre(t *testing.T) {
	t.Parallel()
	const unlisted, asked = "SATELLE_CAN_RUN names role smth", "waits for a machine that can run scribe: "
	for name, c := range map[string]struct {
		table  string
		leaves string
		roles  map[string]string
		beside []string
	}{
		"a table":                             {roleTable, "", map[string]string{"smith": asked, "smth": asked}, []string{"scribe"}},
		"no table":                            {"", "", map[string]string{"smth": unlisted}, nil},
		"a workflow that it leaves to others": {"", "small = \"1h\"\n", map[string]string{"": "it leaves workflow small to other machines"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			primeDoesItsOwn(t, c.table, c.leaves, c.roles, c.beside)
		})
	}
}

func primeDoesItsOwn(t *testing.T, table, leaves string, roles map[string]string, beside []string) {
	t.Helper()
	w := newSmall(t)
	machines := "max_stories = 9\n[machines.nut]\nalias = \"n\"\n"
	if leaves != "" {
		machines += fmt.Sprintf("[machines.%q.leaves]\n%s[machines.nut.leaves]\n%s", w.fullName(), leaves, leaves)
	}
	for name, text := range map[string]string{machinesFile: machines, "workflows/tidy.toml": strings.Replace(tidy, "\"tidy\"\npass", "\"small\"\npass", 1) + "on = \"factory\"\n", "workflows/rules.toml": table + onlyRule} {
		write(t, filepath.Join(w.Root, folder, name), text)
	}
	w.config(smallApplies)
	_, err := w.Apply(t.Context(), Caller{Actor: ann}, asFirst)
	must(t, err)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository"}, ann))
	w.checkPasses()
	ordinary := workOf("sto_1", "small")
	prime, look, applies := ordinary["a step"], ordinary["a gate"], ordinary["a step"]
	prime.Prime, look.Look, applies.Command = true, &engine.Looking{}, "small"
	bare := workOf("sto_bare", "small")
	only := map[string]engine.Action{"a step with prime": prime, "the gate of look": look, "what applies the substrate": applies,
		"a step without a repository": bare["a step"], "a gate without a repository": bare["a gate"]}
	for role, because := range roles {
		w.begun.CanRun = strings.Fields(role)
		w.role.know(nil)
		for what, a := range only {
			w.goes(what+" alone with "+role, a, w.me(), "")
		}
		for what, a := range ordinary {
			w.goes(what+" alone with "+role, a, "", because)
		}
		w.joinedBy(map[string]offer{"attic": {Items: 9, CanRun: beside}})
		for what, a := range only {
			w.goes(what+" beside another machine with "+role, a, "host 1", "")
		}
		for what, a := range ordinary {
			w.goes(what+" beside another machine with "+role, a, "host 2", "")
		}
	}

	w.begun.CanRun = nil
	w.role.know(nil)
	w.sets(hostname(), "max_stories=0")
	w.sets("nut", "max_stories=0")
	for what, a := range only {
		w.goes(what+" alone with nothing new", a, w.me(), "")
	}
	for what, a := range ordinary {
		w.goes(what+" alone with nothing new", a, "", nothingNew)
	}
	w.joinedBy(map[string]offer{"attic": {Items: 9, CanRun: beside}})
	for what, a := range only {
		w.goes(what+" beside another machine with nothing new", a, "host 1", "")
	}
	for what, a := range ordinary {
		w.goes(what+" beside another machine with nothing new", a, "host 2", "")
	}
}

func TestAMachineWithoutWorkOfAnAgentIsGivenNone(t *testing.T) {
	t.Parallel()
	const none = "its roles have no work of an agent, so its agents are not checked"
	w := newSmall(t)
	w.put(someAgentWork("coder"))
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	source, err := w.source()
	must(t, err)
	agents, err := w.agentsAt(t.Context(), source)
	must(t, err)
	must(t, w.heard("coder", agents["coder"], engine.Report{Verdict: engine.Passed}))
	work := workOf("sto_1", "small")
	step, gate := work["a step"], work["a gate"]
	step.Kind, step.Agent, gate.Kind, gate.Agent = engine.KindAgent, "coder", engine.KindCold, "coder"
	only := step
	only.Prime = true
	must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository", Workflow: "written"}, ann))
	bare, look := step, gate
	bare.Item, look.Look = "sto_bare", &engine.Looking{}
	ofAgents := map[string]engine.Action{"a step": step, "a gate": gate, "a step with prime": only, "a step without a repository": bare, "a look": look}
	tests := []string{"tester", "checker"}

	w.begun.CanRun = tests
	w.holdsAll(repositoryOf("child"), agentOf("coder"))
	for what, a := range ofAgents {
		w.goes("alone "+what+" of an agent", a, "", nobody+none)
	}
	s, err := w.Status(t.Context())
	must(t, err)
	if !slices.ContainsFunc(s.Waits, func(l Line) bool {
		return l.Item == "sto_bare" && l.What == "waits for a machine that can run writer: the work of the step"
	}) {
		t.Errorf("while no serve runs, status says %+v", s.Waits)
	}
	for what, a := range work {
		w.goes("alone "+what+" of a command", a, w.me(), "")
	}
	w.joinedBy(map[string]offer{"attic": {Items: 9, CanRun: tests, Has: []string{agentOf("coder")}}})
	for what, a := range ofAgents {
		w.goes("beside another machine "+what+" of an agent", a, "", "m1: "+none)
	}
	for _, what := range []string{"a step", "a gate"} {
		w.goes("on another machine "+what+" of an agent", ofAgents[what], "", nobody+"m1: "+none+"; m2: "+none)
		w.goes("on another machine "+what+" of a command", work[what], "host 2", "")
	}
}

func (w *trial) appliedByAnEarlierRelease(name, text string) {
	w.t.Helper()
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	write(w.t, filepath.Join(w.Root, folder, name), text)
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "An earlier form")
	set.Source = git(w.t, w.Root, "rev-parse", "HEAD")
	_, err := w.Book.Apply(&set, ann)
	must(w.t, err)
}

func TestNoWorkIsGivenOutWhileTheAppliedFilesHaveAKeyThatIsNotReadAnyMore(t *testing.T) {
	t.Parallel()
	const (
		steps  = "workflows/small.toml"
		gates  = "workflows/rules.toml"
		before = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule
		asks   = "name = \"asks\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	)
	for name, c := range map[string]struct{ file, at, key string }{
		"a step":                    {steps, "[steps.first]\n", "labels = [\"signer\"]\n"},
		"a step with an empty list": {steps, "[steps.first]\n", "labels = []\n"},
		"a gate that only waits":    {gates, "[gates.asked]\n", "label_wait = \"0s\"\n"},
		"a gate":                    {gates, "[gates.asked]\n", "labels = [\"signer\"]\nlabel_wait = \"1h\"\n"},
		"a role at a step":          {steps, "[steps.first]\n", "role = \"signer\"\n"},
		"a role at a gate":          {gates, "[gates.asked]\n", "role = \"signer\"\n"},
		"a default":                 {gates, onlyRule, "[can_run]\ndefault = \"signer\"\n"},
		"a list of names":           {gates, onlyRule, "[can_run]\nroles = [\"signer\"]\n"},
		"a machine":                 {machinesFile, "[machines.box]\n", "labels = [\"signer\"]\n"},
		"a machine with none":       {machinesFile, "[machines.box]\n", "labels = []\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			machine, err := os.Hostname()
			must(t, err)
			files := map[string]string{steps: oneStep, gates: before, "workflows/asks.toml": asks, machinesFile: "max_stories = 9\n[machines.box]\nalias = \"far\"\n"}
			w.put(files)
			for id, workflow := range map[string]string{"sto_1": "small", "sto_asked": "asks"} {
				must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
				_, err := w.made(t.Context(), id)
				must(t, err)
				w.recorded(id)
			}
			ask := w.begin("sto_asked", worker)
			must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
			w.holdsAll(repositoryOf("child"), remoteOf("child"))
			work := workOf("sto_1", "small")

			w.appliedByAnEarlierRelease(c.file, strings.Replace(files[c.file], c.at, c.at+c.key, 1))
			w.begin("sto_1", worker)
			_, refused := Check(w.Root)
			holds(t, refused, "can_run.roles takes its place")
			stands := func(when string) {
				t.Helper()
				for what, a := range work {
					w.goes(when+": "+what, a, "", heldBack)
				}
				s, err := w.Status(t.Context())
				must(t, err)
				if s.Replaced != refused.Error() {
					t.Errorf("%s: status says %q, and check %q", when, s.Replaced, refused)
				}
				for id, want := range map[string]string{"sto_1": heldBack, "sto_asked": "gate asked waits for an answer from outside, and nobody looks for it: " + heldBack} {
					if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && l.What == want }) {
						t.Errorf("%s: %s does not wait with %q: %+v", when, id, want, s.Waits)
					}
				}
				if text, err := json.Marshal(s); err != nil || strings.Contains(string(text), "\"Labels\"") || strings.Contains(string(text), "signer") {
					t.Errorf("%s: programs still read the earlier form: %s %v", when, text, err)
				}
			}
			stands("a machine alone")
			w.joinedBy(map[string]offer{"box": {Items: 90}})
			hosts := slices.Clone(w.role.known())
			hosts[0].Machine = machine
			must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
			stands("beside another machine")

			files[gates] = strings.Replace(roleList, "\"small\"", "\"small\", \"asks\"", 1) + before
			files[machinesFile] = fmt.Sprintf("max_stories = 9\n[machines.%q]\ncan_run = [\"orchestrator\"]\n", machine)
			w.put(files)
			for what, a := range work {
				w.goes("once the table is applied: "+what, a, "host 2", "")
			}
			if s, err := w.Status(t.Context()); err != nil || s.Replaced != "" {
				t.Errorf("once the table is applied status says %q: %v", s.Replaced, err)
			}
		})
	}
}

func TestAStoryBegunUnderTheEarlierFormGoesToAnyMachineThatCanRunItsWorkflow(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	gate := "[gates.seen]\ncommand = \"small\"\n" + onlyRule
	w.put(map[string]string{"workflows/small.toml": strings.Replace(oneStep, "pass", "gates = [\"seen\"]\npass", 1), "workflows/rules.toml": gate})
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	flow := set.Workflows["small"]
	flow.Steps = maps.Clone(flow.Steps)
	first := flow.Steps["first"]
	first.Labels = []string{"signer"}
	flow.Steps["first"] = first
	set.Workflows = map[string]engine.Workflow{"small": flow}
	look := set.Gates["seen"]
	look.Role = "tester"
	set.Gates = map[string]engine.Gate{"seen": look}
	_, err := w.Book.Apply(&set, ann)
	must(t, err)
	w.story("sto_1", "child")
	w.recorded("sto_1")
	work := w.begin("sto_1", worker)
	must(t, w.Book.Finish(work.Answer(engine.Passed, ""), satelle))
	w.put(map[string]string{"workflows/rules.toml": roleList + gate,
		machinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"tester\"]\n[machines.barn]\ncan_run = [\"worker\"]\n"})
	due, err := w.Book.Due()
	must(t, err)
	if len(due) != 1 || due[0].Item != "sto_1" || due[0].Gate != "seen" {
		t.Fatalf("of the story this is due: %+v", due)
	}
	w.pushes("sto_1", due[0].Revision.ID)
	w.joinedBy(map[string]offer{"attic": {Items: 9}})
	w.goes("beside a machine with the role that it names the gate", due[0], "", "m2: it can run tester, and workflow small is for worker")
	w.joinedBy(map[string]offer{"attic": {Items: 9}, "barn": {Items: 9}})
	w.goes("beside a machine for its workflow the gate", due[0], "host 3", "")
}

func TestAMachineThatCannotOrchestrateHandsTheRoleBack(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	bare := w.remote("")
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule})
	tests, other := s.member(w, false), s.member(w.clone(), false)
	git(t, other.child, "remote", "set-url", "origin", bare)
	_, err := tests.Join(t.Context(), tests.server, "")
	must(t, err)
	s.withOneKey(true, tests)
	_, err = tests.Join(t.Context(), tests.server, "")
	must(t, err)
	tests.trial.starts(begun{CanRun: []string{"tester"}})
	tests.serve()
	tests.says("this machine is prime under number")
	handed := func() bool {
		hosts, err := tests.askHosts(t.Context(), tests.server, "trial")
		must(t, err)
		return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.This && h.HandedBack && h.Prime })
	}
	tests.until("it hands the role back, and stays prime while it is alone", handed)
	tests.until("it leads as the last resort", tests.orchestrates)
	tests.raisesByCommand("sto_1")
	tests.waits("sto_1", "waits for a machine that can run worker: the work of the step")

	_, err = other.Join(t.Context(), other.server, "")
	must(t, err)
	other.serve()
	tests.says("it hands over to a machine that comes first")
	other.says("this machine is prime under number")
	tests.isRefusedForThePrime()
	other.until("the other machine does the story", func() bool { return other.ended("sto_1") })
	for _, a := range other.did("sto_1", engine.OpStarted) {
		if a.Worker != other.me() {
			t.Errorf("work for another role was given to %s", a.Worker)
		}
	}
}
