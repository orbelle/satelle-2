package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (m *machine) doers(id string) (all []string) {
	m.w.t.Helper()
	for _, e := range m.log() {
		if e.Item == id && e.Did == "started" {
			all = append(all, strings.TrimSpace(e.Step+" "+e.Evidence.Gate)+" on "+e.Evidence.Worker)
		}
	}
	return all
}

func (m *machine) worker() string {
	return strings.Replace(m.shownAs(), "machine-", "host ", 1)
}

func TestAFactoryKeepsAContainerForItsTests(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	const flow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"add\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	person.makeFactory("trial", map[string]string{
		"satelle.toml":           settings("trial", "items = 1\nwork_grace = \"0s\""),
		"machines.toml":          "",
		"workflows/small.toml":   flow,
		"workflows/measure.toml": strings.Replace(flow, "\"small\"", "\"measure\"", 1),
		"workflows/proven.toml":  strings.Replace(strings.Replace(flow, "\"small\"", "\"proven\"", 1), "[\"neat\"]", "[[\"neat\"], [\"tested\"]]", 1),
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"measure\"\nworkflow = \"measure\"\n[[workflows.rule]]\ncategory = \"proven\"\nworkflow = \"proven\"\n[[workflows.rule]]", 1) +
			"[gates.tested]\ncommand = \"look\"\n[can_run.roles]\norchestrator = []\nworker = [\"small\", \"proven\"]\ntester = [\"measure\", { gate = \"tested\" }]\n",
	})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("trial", "containers")

	leads := w.container("leads", key, "SATELLE_CAN_RUN=orchestrator,worker", "SATELLE_MACHINE_TAGS=")
	w.await("the container that can orchestrate is prime", func() bool { return leads.status().prime() })
	if said := leads.ok("status"); !strings.Contains(said, "this machine: lead, leads now, ") || !strings.Contains(said, "can run lead, worker") {
		t.Errorf("status does not say what the container is and can run:\n%s", said)
	}
	both := func(m *machine) []string { return []string{"first on " + m.worker(), "first neat on " + m.worker()} }
	client := w.client()
	plain := client.raises(map[string]any{"key": "one", "title": "one", "text": "Do it\nmake one made | changed", "repository": "trial"})
	w.await("the first story ends", func() bool { return leads.ended(plain) })
	if did := leads.doers(plain); !slices.Equal(did, both(leads)) {
		t.Errorf("of the first story these were started: %q, and not %q", did, both(leads))
	}
	id := client.raises(map[string]any{"key": "two", "title": "two", "text": "Measure it\nmake two made | changed", "category": "measure", "repository": "trial"})
	w.await("the story to measure waits for a machine for tests", func() bool {
		return strings.Contains(leads.ok("status"), "waits for a machine that can run tester: the work of the step")
	})
	if did := leads.doers(id); len(did) != 0 {
		t.Errorf("without a machine for tests these were started: %q", did)
	}

	asked := filepath.Join(w.stage, "asked-on-tests")
	writeFile(t, filepath.Join(commandRoot(t), "tests", "bin", "claude"), "#!/bin/sh\necho \"$@\" >> '"+asked+"'\necho Not logged in\nexit 1\n")
	tests := w.container("tests", key, "SATELLE_CAN_RUN=tester", "SATELLE_MAX_STORIES=1", "SATELLE_MACHINE_TAGS=machine:container,size:small")
	w.await("the story to measure ends", func() bool { return leads.ended(id) })
	if did := leads.doers(id); !slices.Equal(did, both(tests)) {
		t.Errorf("these were started: %q, and not %q", did, both(tests))
	}
	proven := client.raises(map[string]any{"key": "three", "title": "three", "text": "Prove it\nmake three made | changed", "category": "proven", "repository": "trial"})
	w.await("the story with a gate for tests ends", func() bool { return leads.ended(proven) })
	if did, want := leads.doers(proven), append(both(leads), "first tested on "+tests.worker()); !slices.Equal(did, want) {
		t.Errorf("of the story with a gate for tests these were started: %q, and not %q", did, want)
	}
	w.await("the views of the machines say what each can run", func() bool {
		return strings.Contains(w.opened("machines", leads.shownAs()), "Role lead Can run lead, worker, from its start") &&
			strings.Contains(w.opened("machines", tests.shownAs()), "Role worker Can run tester, from its start")
	})
	if said, err := os.ReadFile(asked); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("on the machine for tests an agent was called: %s %v", said, err)
	}
	for what, said := range map[string]string{"status": tests.ok("status"), "the view of the machine": w.opened("machines", tests.shownAs())} {
		if strings.Contains(said, "coder") {
			t.Errorf("%s names an agent of the machine for tests:\n%s", what, said)
		}
	}
	for m, want := range map[*machine]string{leads: "Max stories dynamic the usual value", tests: "Max stories 1 said by the machine when it joined"} {
		if said := w.opened("machines", m.shownAs()); !strings.Contains(said, want) {
			t.Errorf("the view of the machine does not say %q:\n%s", want, said)
		}
	}
	const tagged = "tags machine:container, size:small"
	if said := leads.ok("status"); strings.Count(said, "  tags ") != 1 || !strings.Contains(said, tagged) {
		t.Errorf("status does not say %q of the container for tests alone:\n%s", tagged, said)
	}
	runs := func(tag string) (all []string) {
		var got struct {
			Parts struct {
				Events struct{ Rows []struct{ Did, Item string } }
			}
		}
		if err := json.Unmarshal([]byte(leads.ok("query", fmt.Sprintf(`{"version":1,"parts":{"events":{"where":{"machine_tags":%q},"give":["did","item"]}}}`, tag))), &got); err != nil {
			t.Fatal(err)
		}
		for _, r := range got.Parts.Events.Rows {
			all = append(all, r.Did+" "+r.Item)
		}
		return all
	}
	want := []string{"started " + id, "finished " + id, "started " + id, "finished " + id, "started " + proven, "finished " + proven}
	name, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	person.ok("setting", "machine_tags=machine:other", "--machine", name, "it is another kind now")
	w.await("the container has the other tag", func() bool { return strings.Contains(leads.ok("status"), "  tags machine:other") })
	if err := tests.serving.Stop(); err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string][]string{"machine:container": want, "size:small": want, "machine:other": nil} {
		if got := runs(tag); !slices.Equal(got, want) {
			t.Errorf("with the tag %s these were recorded: %q, and not %q", tag, got, want)
		}
	}
}

func TestAMachineAloneTakesTheWorkItLeavesToOthersAfterItsTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	name, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	const (
		long = 15 * time.Second
		flow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"add\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"second\"\n[steps.second]\ncommand = \"look\"\npass = \"last\"\n[steps.last]\nend = true\n"
	)
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"machines.toml":        fmt.Sprintf("max_stories = 2\nmachine_type = \"server\"\n[machines.%q]\nleaves = { small = %q }\n", name, long),
		"workflows/small.toml": flow,
		"workflows/plain.toml": strings.Replace(flow, "\"small\"", "\"plain\"", 1),
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"plain\"\nworkflow = \"plain\"\n[[workflows.rule]]", 1),
	})
	m.serve()
	left := m.raise("one", "Do it")
	plain := m.raise("two", "Do it", "category = \"plain\"")
	w.await("status says until when the story is left to others", func() bool {
		return strings.Contains(m.ok("status"), "it leaves workflow small to other machines until ")
	})
	w.await("both stories end", func() bool { return m.ended(left, plain) })
	waited := func(id string) (all []time.Duration) {
		var before time.Time
		for _, e := range m.log() {
			if e.Item != id {
				continue
			}
			if e.Did == "started" {
				all = append(all, e.At.Sub(before))
			}
			if e.Did == "created" || e.Did == "finished" {
				before = e.At
			}
		}
		return all
	}
	if all := waited(left); len(all) != 3 || all[0] < long || all[1] >= long || all[2] >= long {
		t.Errorf("the work of the story that is left to others waited %v", all)
	}
	if all := waited(plain); len(all) != 3 || slices.Max(all) >= long {
		t.Errorf("the work of the other story waited %v", all)
	}
}
