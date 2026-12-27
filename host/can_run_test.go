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

const roleList = "[can_run]\nroles = [\"orchestrator\", \"worker\", \"tester\"]\ndefault = \"worker\"\n"

func TestAMachineThatCanRunSomeRolesGetsOnlyTheirWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	const nuc = "max_stories = 9\n[machines.nuc]\ncan_run = [\"orchestrator\"]\n"
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule, machinesFile: nuc + "[machines.attic]\ncan_run = [\"tester\"]\n[machines.barn]\ncan_run = [\"worker\"]\n",
		"workflows/tidy.toml": strings.Replace(tidy, "command = \"tidy\"\n", "command = \"small\"\nrole = \"tester\"\n", 1) + "on = \"machine\"\n"})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	goes := func(when, role, want, because string) {
		t.Helper()
		step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, ForRole: role}
		gate, check := step, step
		gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
		for what, a := range map[string]engine.Action{"a step": step, "a gate": gate, "a look for an answer": check} {
			w.goes(when+": "+what+" for "+role, a, want, because)
		}
	}
	free := offer{Items: 9}
	says := func(roles ...string) offer { return offer{Items: 9, CanRun: roles} }
	const testr = "SATELLE_CAN_RUN names role testr, which the workflows do not list"

	w.joinedBy(map[string]offer{"attic": free, "barn": free})
	goes("roles from the file", "tester", "host 2", "")
	goes("roles from the file", "worker", "host 3", "")
	w.joinedBy(map[string]offer{"barn": says("tester")})
	goes("the file before what the machine said", "tester", "", "m2: it can run worker, and not tester")
	goes("the file before what the machine said", "worker", "host 2", "")
	w.joinedBy(map[string]offer{"box": says("tester")})
	goes("a role from the start", "tester", "host 2", "")
	goes("a role from the start", "worker", "", "m1: it can run orchestrator, and not worker; m2: it can run tester, and not worker")
	w.joinedBy(map[string]offer{"box": says("tester", "testr")})
	goes("a role that is not listed", "tester", "", "m2: "+testr)
	w.joinedBy(map[string]offer{"box": free})
	goes("no can_run", "tester", "host 2", "")
	goes("no can_run", "worker", "host 2", "")

	by := engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	joins := func(names map[string]offer) {
		t.Helper()
		w.joinedBy(names)
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
		}))
	}
	joins(map[string]offer{"barn": free})
	_, err := w.StartSchedule("tidy", "", by)
	holds(t, err, "no run of schedule tidy starts: nuc: it can run orchestrator, and not tester; barn: it can run worker, and not tester")
	joins(map[string]offer{"attic": free, "barn": free})
	_, err = w.StartSchedule("tidy", "barn", by)
	holds(t, err, "no run of schedule tidy starts: barn: it can run worker, and not tester")
	if ids, err := w.StartSchedule("tidy", "", by); err != nil || len(ids) != 1 || w.runOf(ids[0]).Machine != "host 2" {
		t.Errorf("a schedule for each machine has the runs %v: %v", ids, err)
	}
	for who, want := range map[string]bool{"host 1": false, "host 2": true, "host 3": false} {
		if got := w.runsSchedule("tidy", who); got != want {
			t.Errorf("%s has a run of its own when the time comes: %v", who, got)
		}
	}
	now, err := w.Status(t.Context())
	must(t, err)
	if len(now.Schedules) != 1 || now.Schedules[0].Machine != "attic" {
		t.Errorf("status lists the schedule for %+v", now.Schedules)
	}

	w.put(map[string]string{"workflows/rules.toml": onlyRule, machinesFile: "max_stories = 9\n", "workflows/tidy.toml": "name = \"tidy\"\nstart = \"last\"\n[steps.last]\ncommand = \"small\"\npass = \"over\"\n[steps.over]\nend = true\n"})
	w.joinedBy(map[string]offer{"box": {Items: 90}})
	w.goes("a step in a factory without a list", engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}, "host 2", "")
	w.joinedBy(map[string]offer{"box": {Items: 90, CanRun: []string{"testr"}}})
	w.goes("a step beside a machine that names a role", engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}, "host 1", "")
}

const roleTable = "[can_run.roles]\norchestrator = []\nscribe = [\"small\"]\nsmith = [\"tidy\"]\n"

func workOf(id, workflow string) map[string]engine.Action {
	step := engine.Action{Item: id, Workflow: workflow, Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	return map[string]engine.Action{"a step": step, "a gate": gate, "a look for an answer": check}
}

func TestAMachineGetsTheWorkOfTheWorkflowsOfItsRoles(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": roleTable + onlyRule, "workflows/tidy.toml": strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
		machinesFile: "max_stories = 9\n[machines.nuc]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"scribe\"]\n[machines.barn]\ncan_run = [\"smith\"]\n"})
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
	goes("the file before what the machine said", "tidy", "", "m1: it can run orchestrator, and workflow tidy is for smith; m2: it can run scribe, and workflow tidy is for smith")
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
}

func TestThePrimeDoesWhatOnlyItMayDoWhateverItsRolesAre(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	for name, text := range map[string]string{machinesFile: "max_stories = 9\n", "workflows/tidy.toml": strings.Replace(tidy, "\"tidy\"\npass", "\"small\"\npass", 1) + "on = \"factory\"\n", "workflows/rules.toml": roleTable + onlyRule} {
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
	for role, because := range map[string]string{"smith": "it can run smith, and workflow small is for scribe", "smth": "SATELLE_CAN_RUN names role smth"} {
		w.begun.CanRun = []string{role}
		w.role.know(nil)
		for what, a := range only {
			w.goes(what+" alone with "+role, a, w.me(), "")
		}
		for what, a := range ordinary {
			w.goes(what+" alone with "+role, a, "", because)
		}
		w.joinedBy(map[string]offer{"attic": {Items: 9, CanRun: []string{"scribe"}}})
		for what, a := range only {
			w.goes(what+" beside another machine with "+role, a, "host 1", "")
		}
		for what, a := range ordinary {
			w.goes(what+" beside another machine with "+role, a, "host 2", "")
		}
	}
}

func (w *trial) appliedByAnEarlierRelease(name, text string) {
	w.t.Helper()
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	write(w.t, filepath.Join(w.Root, folder, name), text)
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "Labels")
	set.Source = git(w.t, w.Root, "rev-parse", "HEAD")
	_, err := w.Book.Apply(&set, ann)
	must(w.t, err)
}

func TestNoWorkIsGivenOutWhileTheAppliedFilesHaveLabels(t *testing.T) {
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
			step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
			gate, check := step, step
			gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
			work := map[string]engine.Action{"a step": step, "a gate": gate, "a look for an answer": check}

			w.appliedByAnEarlierRelease(c.file, strings.Replace(files[c.file], c.at, c.at+c.key, 1))
			w.begin("sto_1", worker)
			_, refused := Check(w.Root)
			holds(t, refused, "can_run takes its place")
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
					t.Errorf("%s: programs still read labels: %s %v", when, text, err)
				}
			}
			stands("a machine alone")
			w.joinedBy(map[string]offer{"box": {Items: 90}})
			hosts := slices.Clone(w.role.known())
			hosts[0].Machine = machine
			must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
			stands("beside another machine")

			files[gates] = roleList + before
			files[machinesFile] = fmt.Sprintf("max_stories = 9\n[machines.%q]\ncan_run = [\"orchestrator\"]\n", machine)
			w.put(files)
			for what, a := range work {
				a.ForRole = "worker"
				w.goes("once can_run is applied: "+what, a, "host 2", "")
			}
			if s, err := w.Status(t.Context()); err != nil || s.Replaced != "" {
				t.Errorf("once can_run is applied status says %q: %v", s.Replaced, err)
			}
		})
	}
}

func TestAStoryBegunUnderLabelsGoesToAnyMachineThatCanRunItsRole(t *testing.T) {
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
	_, err := w.Book.Apply(&set, ann)
	must(t, err)
	w.story("sto_1", "child")
	w.recorded("sto_1")
	work := w.begin("sto_1", worker)
	must(t, w.Book.Finish(work.Answer(engine.Passed, ""), satelle))
	w.put(map[string]string{"workflows/rules.toml": roleList + gate,
		machinesFile: "max_stories = 9\n[machines.nuc]\ncan_run = [\"orchestrator\"]\n[machines.attic]\ncan_run = [\"tester\"]\n[machines.barn]\ncan_run = [\"worker\"]\n"})
	due, err := w.Book.Due()
	must(t, err)
	if len(due) != 1 || due[0].Item != "sto_1" || due[0].Gate != "seen" {
		t.Fatalf("of the story this is due: %+v", due)
	}
	w.pushed.Store("sto_1", due[0].Revision.ID)
	w.joinedBy(map[string]offer{"attic": {Items: 9}})
	w.goes("beside a machine for another role the gate", due[0], "", "m2: it can run tester, and not worker")
	w.joinedBy(map[string]offer{"attic": {Items: 9}, "barn": {Items: 9}})
	w.goes("beside a machine for its role the gate", due[0], "host 3", "")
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
	tests.trial.starts(begun{CanRun: []string{"tester"}})
	tests.serve()
	tests.says("this machine is prime under number")
	handed := func() bool {
		hosts, err := tests.askHosts(t.Context(), tests.server, "trial")
		must(t, err)
		return slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.This && h.HandedBack && h.Prime })
	}
	tests.until("it hands the role back, and stays prime while it is alone", handed)
	tests.raise("sto_1")
	tests.waits("sto_1", "waits for a machine that can run worker: the work of the step")

	_, err = other.Join(t.Context(), other.server, "")
	must(t, err)
	other.serve()
	tests.says("it hands over to a machine that comes first")
	other.says("this machine is prime under number")
	other.until("the other machine does the story", func() bool { return other.ended("sto_1") })
	for _, a := range other.did("sto_1", engine.OpStarted) {
		if a.Worker != "host 2" {
			t.Errorf("work for another role was given to %s", a.Worker)
		}
	}
}
