package host

import (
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
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule, machinesFile: nuc + "[machines.attic]\ncan_run = [\"tester\"]\n[machines.barn]\ncan_run = [\"worker\"]\nlabels = [\"signer\"]\n",
		"workflows/tidy.toml": strings.Replace(tidy, "command = \"tidy\"\n", "command = \"small\"\nrole = \"tester\"\n", 1) + "on = \"machine\"\n"})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	goes := func(when, role, want, because string, labels ...string) {
		t.Helper()
		step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, ForRole: role, Labels: labels}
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
	goes("a role and a label", "worker", "host 3", "", "signer")
	goes("a role on one machine and a label on another", "tester", "", "attic: "+noLabel, "signer")
	w.joinedBy(map[string]offer{"barn": says("tester")})
	goes("the file before what the machine said", "tester", "", "barn: it can run worker, and not tester")
	goes("the file before what the machine said", "worker", "host 2", "")
	w.joinedBy(map[string]offer{"box": says("tester")})
	goes("a role from the start", "tester", "host 2", "")
	goes("a role from the start", "worker", "", "nuc: it can run orchestrator, and not worker; box: it can run tester, and not worker")
	w.joinedBy(map[string]offer{"box": says("tester", "testr")})
	goes("a role that is not listed", "tester", "", "box: "+testr)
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
