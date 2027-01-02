package share_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const roleTable = "[can_run.roles]\norchestrator = []\nscribe = [\"small\"]\nsmith = [\"tidy\"]\n"

func TestAMachineGetsTheWorkOfTheWorkflowsOfItsRoles(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/rules.toml": roleTable + hosttest.OnlyRule, "workflows/tidy.toml": strings.Replace(hosttest.Tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
		factory.MachinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"scribe\"]\n[machines.barn]\ncan_run = [\"smith\"]\n"})
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	goes := func(when, workflow, want, because string) {
		t.Helper()
		for what, a := range hosttest.WorkOf("sto_1", workflow) {
			w.GoesAs(when+": "+what+" of "+workflow, a, want, because)
		}
	}
	says := func(roles ...string) factory.Offer { return factory.Offer{Items: 9, CanRun: roles} }

	w.JoinedBy(map[string]factory.Offer{"attic": says(), "barn": says()})
	goes("roles from the file", "small", "host 2", "")
	goes("roles from the file", "tidy", "host 3", "")
	w.JoinedBy(map[string]factory.Offer{"attic": says("smith")})
	goes("the file before what the machine said", "tidy", "", "m1: it can run lead, and workflow tidy is for smith; m2: it can run scribe, and workflow tidy is for smith")
	w.JoinedBy(map[string]factory.Offer{"box": says("smith")})
	goes("a role from the start", "tidy", "host 2", "")
	goes("a role from the start", "small", "", "m2: it can run smith, and workflow small is for scribe")
	w.JoinedBy(map[string]factory.Offer{"box": says("scribe", "smith")})
	goes("both roles", "small", "host 2", "")
	goes("both roles", "tidy", "host 2", "")
	w.JoinedBy(map[string]factory.Offer{"box": says()})
	goes("no role", "small", "host 2", "")
	goes("no role", "tidy", "host 2", "")
	w.JoinedBy(map[string]factory.Offer{"box": says("scribe", "smth")})
	goes("a role that is not listed", "small", "", "m2: SATELLE_CAN_RUN names role smth, which the workflows do not list")

	by := engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	w.JoinedBy(map[string]factory.Offer{"attic": says(), "barn": says(), "box": says()})
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.Role.Known()}
	}))
	_, err := w.StartSchedule("tidy", "attic", by)
	hosttest.Holds(t, err, "no run of schedule tidy starts: attic: it can run scribe, and workflow tidy is for smith")
	ids, err := w.StartSchedule("tidy", "", by)
	hosttest.Must(t, err)
	var on []string
	for _, id := range ids {
		on = append(on, w.RunOf(id).Machine)
	}
	if !slices.Equal(on, []string{"host 3", "host 4"}) {
		t.Errorf("a schedule for each machine runs on %q", on)
	}
	for who, want := range map[string]bool{"host 1": false, "host 2": false, "host 3": true, "host 4": true} {
		if got := w.RunsSchedule("tidy", who); got != want {
			t.Errorf("%s has a run of its own when the time comes: %v", who, got)
		}
	}
	now, err := w.Status(t.Context())
	hosttest.Must(t, err)
	on = nil
	for _, s := range now.Schedules {
		on = append(on, s.Machine)
	}
	if !slices.Equal(on, []string{"barn", "box"}) {
		t.Errorf("status lists the schedule for %q", on)
	}

	w.AllSent()
	w.Sets("attic", "max_stories=0")
	w.Sets("barn", "max_stories=0")
	_, err = w.StartSchedule("tidy", "attic", by)
	hosttest.Holds(t, err, "no run of schedule tidy starts: attic: it can run scribe, and workflow tidy is for smith")
	if w.RunsSchedule("tidy", "host 2") {
		t.Error("a machine that takes nothing new has a run of a workflow that its role lacks")
	}
	for what, a := range hosttest.WorkOf(ids[0], "tidy") {
		w.GoesAs("with nothing new: "+what+" of its own task", a, "host 3", "")
	}
	w.Edit(factory.MachinesFile, "can_run = [\"smith\"]", "can_run = [\"scribe\"]")
	w.Put(nil)
	for what, a := range hosttest.WorkOf(ids[0], "tidy") {
		w.GoesAs("with nothing new and without the role: "+what+" of its own task", a, "", "it can run scribe, and workflow tidy is for smith")
	}
	w.Sets("attic", "max_stories=")
	w.Sets("barn", "max_stories=")

	w.Put(map[string]string{"workflows/rules.toml": hosttest.OnlyRule, factory.MachinesFile: "max_stories = 9\n"})
	w.JoinedBy(map[string]factory.Offer{"box": {Items: 90}})
	w.GoesAs("a step in a factory without a table", hosttest.WorkOf("sto_1", "small")["a step"], "host 2", "")
	w.JoinedBy(map[string]factory.Offer{"box": {Items: 90, CanRun: []string{"smth"}}})
	w.GoesAs("a step beside a machine that names a role in a factory without a table", hosttest.WorkOf("sto_1", "small")["a step"], "host 1", "")

	for table, others := range map[string][]string{"lead": {"lead", "orchestrator"}, "orchestrator": {"lead"}} {
		w.Put(map[string]string{"workflows/rules.toml": "[can_run.roles]\n" + table + " = [\"small\"]\nscribe = []\nsmith = [\"tidy\"]\n" + hosttest.OnlyRule,
			factory.MachinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"scribe\"]\n[machines.attic]\ncan_run = [\"lead\"]\n"})
		leads := map[string]factory.Offer{"attic from the file": says()}
		for _, word := range others {
			leads["box that said "+word] = says(word)
		}
		for name, said := range leads {
			machine, _, _ := strings.Cut(name, " ")
			w.JoinedBy(map[string]factory.Offer{machine: said})
			goes(table+" in the table, "+name, "small", "host 2", "")
			goes(table+" in the table, "+name, "tidy", "", "m2: it can run lead, and workflow tidy is for smith")
		}
	}
}

const gatesOfSmall = "[gates.seen]\ncommand = \"small\"\n[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + hosttest.OnlyRule

func TestAGateThatARoleListsGoesOnlyToAMachineWithThatRole(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	lists := func(gates string) {
		t.Helper()
		w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.OneStep, "pass", "gates = [\"seen\", \"asked\"]\npass", 1),
			"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\ntester = [" + gates + "]\n" + gatesOfSmall,
			factory.MachinesFile:   "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"worker\"]\n[machines.barn]\ncan_run = [\"tester\"]\n"})
	}
	lists("{ gate = \"seen\" }")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	work := hosttest.WorkOf("sto_1", "small")
	free := factory.Offer{Items: 9}

	w.JoinedBy(map[string]factory.Offer{"attic": free, "barn": free})
	w.GoesAs("beside both the step", work["a step"], "host 2", "")
	w.GoesAs("beside both the gate that no role lists", work["a look for an answer"], "host 2", "")
	w.GoesAs("beside both the script ask of that gate", work["the script ask"], "host 2", "")
	w.GoesAs("beside both the listed gate", work["a gate"], "host 3", "")
	w.JoinedBy(map[string]factory.Offer{"attic": free})
	w.GoesAs("beside a machine for the workflow the listed gate", work["a gate"], "", "m2: it can run worker, and gate seen is for tester")
	w.JoinedBy(map[string]factory.Offer{"barn": free})
	w.GoesAs("beside a machine for the gate that gate", work["a gate"], "host 2", "")
	w.GoesAs("beside a machine for the gate the step", work["a step"], "", "m2: it can run tester, and workflow small is for worker")
	w.GoesAs("beside a machine for the gate another gate", work["a look for an answer"], "", "m2: it can run tester, and workflow small is for worker")
	w.JoinedBy(map[string]factory.Offer{"box": free})
	for what, a := range work {
		w.GoesAs("beside a machine without roles "+what, a, "host 2", "")
	}

	lists("{ gate = \"seen\" }, { gate = \"asked\" }")
	w.JoinedBy(map[string]factory.Offer{"attic": free})
	w.GoesAs("beside a machine for the workflow the look for an answer of a listed gate", work["a look for an answer"], "", "m2: it can run worker, and gate asked is for tester")
	w.JoinedBy(map[string]factory.Offer{"attic": free, "barn": free})
	w.GoesAs("beside both the look for an answer of a listed gate", work["a look for an answer"], "host 3", "")
	w.GoesAs("beside both the script ask of a listed gate", work["the script ask"], "host 3", "")
}

func TestThePrimeDoesWhatOnlyItMayDoWhateverItsRolesAre(t *testing.T) {
	testutil.Beside(t)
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
			testutil.Beside(t)
			primeDoesItsOwn(t, c.table, c.leaves, c.roles, c.beside)
		})
	}
}

func primeDoesItsOwn(t *testing.T, table, leaves string, roles map[string]string, beside []string) {
	t.Helper()
	w := hosttest.NewSmall(t)
	machines := "max_stories = 9\n[machines.nut]\nalias = \"n\"\n"
	if leaves != "" {
		machines += fmt.Sprintf("[machines.%q.leaves]\n%s[machines.nut.leaves]\n%s", w.FullName(), leaves, leaves)
	}
	for name, text := range map[string]string{factory.MachinesFile: machines, "workflows/tidy.toml": strings.Replace(hosttest.Tidy, "\"tidy\"\npass", "\"small\"\npass", 1) + "on = \"factory\"\n", "workflows/rules.toml": table + hosttest.OnlyRule} {
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, name), text)
	}
	w.ConfigWith(hosttest.SmallApplies)
	_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, hosttest.AsFirst)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository"}, hosttest.Ann))
	w.CheckPasses()
	ordinary := hosttest.WorkOf("sto_1", "small")
	prime, look, applies := ordinary["a step"], ordinary["a gate"], ordinary["a step"]
	prime.Prime, look.Look, applies.Command = true, &engine.Looking{}, "small"
	bare := hosttest.WorkOf("sto_bare", "small")
	only := map[string]engine.Action{"a step with prime": prime, "the gate of look": look, "what applies the substrate": applies,
		"a step without a repository": bare["a step"], "a gate without a repository": bare["a gate"]}
	for role, because := range roles {
		w.Begun.CanRun = strings.Fields(role)
		w.Role.Know(nil)
		for what, a := range only {
			w.GoesAs(what+" alone with "+role, a, w.Me(), "")
		}
		for what, a := range ordinary {
			w.GoesAs(what+" alone with "+role, a, "", because)
		}
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, CanRun: beside}})
		for what, a := range only {
			w.GoesAs(what+" beside another machine with "+role, a, "host 1", "")
		}
		for what, a := range ordinary {
			w.GoesAs(what+" beside another machine with "+role, a, "host 2", "")
		}
	}

	w.Begun.CanRun = nil
	w.Role.Know(nil)
	w.Sets(factory.Hostname(), "max_stories=0")
	w.Sets("nut", "max_stories=0")
	for what, a := range only {
		w.GoesAs(what+" alone with nothing new", a, w.Me(), "")
	}
	for what, a := range ordinary {
		w.GoesAs(what+" alone with nothing new", a, "", share.NothingNew)
	}
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, CanRun: beside}})
	for what, a := range only {
		w.GoesAs(what+" beside another machine with nothing new", a, "host 1", "")
	}
	for what, a := range ordinary {
		w.GoesAs(what+" beside another machine with nothing new", a, "host 2", "")
	}
}

func TestAMachineWithoutWorkOfAnAgentIsGivenNone(t *testing.T) {
	testutil.Beside(t)
	const none = "its roles have no work of an agent, so its agents are not checked"
	w := hosttest.NewSmall(t)
	w.Put(hosttest.SomeAgentWork("coder"))
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	source, err := w.Source()
	hosttest.Must(t, err)
	agents, err := w.AgentsAt(t.Context(), source)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Heard("coder", agents["coder"], engine.Report{Verdict: engine.Passed}))
	work := hosttest.WorkOf("sto_1", "small")
	step, gate := work["a step"], work["a gate"]
	step.Kind, step.Agent, gate.Kind, gate.Agent = engine.KindAgent, "coder", engine.KindCold, "coder"
	only := step
	only.Prime = true
	ofAgents := map[string]engine.Action{"a step": step, "a gate": gate, "a step with prime": only}
	tests := []string{"tester", "checker"}

	w.Begun.CanRun = tests
	w.HoldsAll(factory.RepositoryOf("child"), factory.AgentOf("coder"))
	for what, a := range ofAgents {
		w.GoesAs("alone "+what+" of an agent", a, "", factory.Nobody+none)
	}
	hosttest.Must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository", Workflow: "written"}, hosttest.Ann))
	s, err := w.Status(t.Context())
	hosttest.Must(t, err)
	if !slices.ContainsFunc(s.Waits, func(l factory.Line) bool { return l.Item == "sto_bare" && l.What == factory.Nobody+none }) {
		t.Errorf("while no serve runs, status says %+v", s.Waits)
	}
	for what, a := range work {
		w.GoesAs("alone "+what+" of a command", a, w.Me(), "")
	}
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, CanRun: tests, Has: []string{factory.AgentOf("coder")}}})
	for what, a := range ofAgents {
		w.GoesAs("beside another machine "+what+" of an agent", a, "", "m1: "+none)
	}
	for _, what := range []string{"a step", "a gate"} {
		w.GoesAs("on another machine "+what+" of an agent", ofAgents[what], "", factory.Nobody+"m1: "+none+"; m2: "+none)
		w.GoesAs("on another machine "+what+" of a command", work[what], "host 2", "")
	}
}

func TestNoWorkIsGivenOutWhileTheAppliedFilesHaveAKeyThatIsNotReadAnyMore(t *testing.T) {
	testutil.Beside(t)
	const (
		steps  = "workflows/small.toml"
		gates  = "workflows/rules.toml"
		before = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + hosttest.OnlyRule
		asks   = "name = \"asks\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	)
	for name, c := range map[string]struct{ file, at, key string }{
		"a step":                    {steps, "[steps.first]\n", "labels = [\"signer\"]\n"},
		"a step with an empty list": {steps, "[steps.first]\n", "labels = []\n"},
		"a gate that only waits":    {gates, "[gates.asked]\n", "label_wait = \"0s\"\n"},
		"a gate":                    {gates, "[gates.asked]\n", "labels = [\"signer\"]\nlabel_wait = \"1h\"\n"},
		"a role at a step":          {steps, "[steps.first]\n", "role = \"signer\"\n"},
		"a role at a gate":          {gates, "[gates.asked]\n", "role = \"signer\"\n"},
		"a default":                 {gates, hosttest.OnlyRule, "[can_run]\ndefault = \"signer\"\n"},
		"a list of names":           {gates, hosttest.OnlyRule, "[can_run]\nroles = [\"signer\"]\n"},
		"a machine":                 {factory.MachinesFile, "[machines.box]\n", "labels = [\"signer\"]\n"},
		"a machine with none":       {factory.MachinesFile, "[machines.box]\n", "labels = []\n"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			machine, err := os.Hostname()
			hosttest.Must(t, err)
			files := map[string]string{steps: hosttest.OneStep, gates: before, "workflows/asks.toml": asks, factory.MachinesFile: "max_stories = 9\n[machines.box]\nalias = \"far\"\n"}
			w.Put(files)
			for id, workflow := range map[string]string{"sto_1": "small", "sto_asked": "asks"} {
				hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, hosttest.Ann))
				_, err := w.Made(t.Context(), id)
				hosttest.Must(t, err)
				w.Recorded(id)
			}
			ask := w.Begin("sto_asked", factory.Worker)
			hosttest.Must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), factory.Satelle))
			w.HoldsAll(factory.RepositoryOf("child"), factory.RemoteOf("child"))
			work := hosttest.WorkOf("sto_1", "small")

			w.AppliedByAnEarlierRelease(c.file, strings.Replace(files[c.file], c.at, c.at+c.key, 1))
			w.Begin("sto_1", factory.Worker)
			_, refused := factory.Check(w.Root)
			hosttest.Holds(t, refused, "can_run.roles takes its place")
			stands := func(when string) {
				t.Helper()
				for what, a := range work {
					w.GoesAs(when+": "+what, a, "", share.HeldBack)
				}
				s, err := w.Status(t.Context())
				hosttest.Must(t, err)
				if s.Replaced != refused.Error() {
					t.Errorf("%s: status says %q, and check %q", when, s.Replaced, refused)
				}
				for id, want := range map[string]string{"sto_1": share.HeldBack, "sto_asked": "gate asked waits for an answer from outside, and nobody looks for it: " + share.HeldBack} {
					if !slices.ContainsFunc(s.Waits, func(l factory.Line) bool { return l.Item == id && l.What == want }) {
						t.Errorf("%s: %s does not wait with %q: %+v", when, id, want, s.Waits)
					}
				}
				if text, err := json.Marshal(s); err != nil || strings.Contains(string(text), "\"Labels\"") || strings.Contains(string(text), "signer") {
					t.Errorf("%s: programs still read the earlier form: %s %v", when, text, err)
				}
			}
			stands("a machine alone")
			w.JoinedBy(map[string]factory.Offer{"box": {Items: 90}})
			hosts := slices.Clone(w.Role.Known())
			hosts[0].Machine = machine
			hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
				return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts}
			}))
			stands("beside another machine")

			files[gates] = strings.Replace(hosttest.RoleList, "\"small\"", "\"small\", \"asks\"", 1) + before
			files[factory.MachinesFile] = fmt.Sprintf("max_stories = 9\n[machines.%q]\ncan_run = [\"orchestrator\"]\n", machine)
			w.Put(files)
			for what, a := range work {
				w.GoesAs("once the table is applied: "+what, a, "host 2", "")
			}
			if s, err := w.Status(t.Context()); err != nil || s.Replaced != "" {
				t.Errorf("once the table is applied status says %q: %v", s.Replaced, err)
			}
		})
	}
}

func TestAStoryBegunUnderTheEarlierFormGoesToAnyMachineThatCanRunItsWorkflow(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	gate := "[gates.seen]\ncommand = \"small\"\n" + hosttest.OnlyRule
	w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.OneStep, "pass", "gates = [\"seen\"]\npass", 1), "workflows/rules.toml": gate})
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
	_, err := w.Book.Apply(&set, hosttest.Ann)
	hosttest.Must(t, err)
	w.Story("sto_1", "child")
	w.Recorded("sto_1")
	work := w.Begin("sto_1", factory.Worker)
	hosttest.Must(t, w.Book.Finish(work.Answer(engine.Passed, ""), factory.Satelle))
	w.Put(map[string]string{"workflows/rules.toml": hosttest.RoleList + gate,
		factory.MachinesFile: "max_stories = 9\n[machines.nut]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"tester\"]\n[machines.barn]\ncan_run = [\"worker\"]\n"})
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	if len(due) != 1 || due[0].Item != "sto_1" || due[0].Gate != "seen" {
		t.Fatalf("of the story this is due: %+v", due)
	}
	w.Pushes("sto_1", due[0].Revision.ID)
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9}})
	w.GoesAs("beside a machine with the role that it names the gate", due[0], "", "m2: it can run tester, and workflow small is for worker")
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9}, "barn": {Items: 9}})
	w.GoesAs("beside a machine for its workflow the gate", due[0], "host 3", "")
}

func TestAMachineThatCannotOrchestrateHandsTheRoleBack(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	bare := w.Remote("")
	w.Put(map[string]string{"workflows/rules.toml": hosttest.RoleList + hosttest.OnlyRule})
	tests, other := s.Member(w, false), s.Member(w.Clone(), false)
	hosttest.Git(t, other.Child, "remote", "set-url", "origin", bare)
	_, err := tests.Join(t.Context(), tests.Server, "")
	hosttest.Must(t, err)
	s.WithOneKey(true, tests)
	_, err = tests.Join(t.Context(), tests.Server, "")
	hosttest.Must(t, err)
	tests.Trial.Starts(factory.Begun{CanRun: []string{"tester"}})
	tests.ServeNow()
	tests.Says("this machine is prime under number")
	handed := func() bool {
		hosts, err := tests.AskHosts(t.Context(), tests.Server, "trial")
		hosttest.Must(t, err)
		return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.This && h.HandedBack && h.Prime })
	}
	tests.Until("it hands the role back, and stays prime while it is alone", handed)
	tests.Until("it leads as the last resort", tests.Orchestrates)
	tests.RaisesByCommand("sto_1")
	tests.Waits("sto_1", "waits for a machine that can run worker: the work of the step")

	_, err = other.Join(t.Context(), other.Server, "")
	hosttest.Must(t, err)
	other.ServeNow()
	tests.Says("it hands over to a machine that comes first")
	other.Says("this machine is prime under number")
	tests.IsRefusedForThePrime()
	other.Until("the other machine does the story", func() bool { return other.Ended("sto_1") })
	for _, a := range other.Did("sto_1", engine.OpStarted) {
		if a.Worker != other.Me() {
			t.Errorf("work for another role was given to %s", a.Worker)
		}
	}
}
