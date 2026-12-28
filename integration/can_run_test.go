package integration

import (
	"slices"
	"strings"
	"testing"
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
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"measure\"\nworkflow = \"measure\"\n[[workflows.rule]]", 1) +
			"[can_run.roles]\norchestrator = []\nworker = [\"small\"]\ntester = [\"measure\"]\n",
	})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("containers")

	leads := w.container("leads", key, "SATELLE_CAN_RUN=orchestrator,worker")
	w.await("the container that can orchestrate is prime", func() bool { return leads.status().prime() })
	if said := leads.ok("status"); !strings.Contains(said, "this machine: orchestrator, ") || !strings.Contains(said, "can run orchestrator, worker") {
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

	tests := w.container("tests", key, "SATELLE_CAN_RUN=tester", "SATELLE_MAX_STORIES=1")
	w.await("the story to measure ends", func() bool { return leads.ended(id) })
	if did := leads.doers(id); !slices.Equal(did, both(tests)) {
		t.Errorf("these were started: %q, and not %q", did, both(tests))
	}
	w.await("the views of the machines say what each can run", func() bool {
		return strings.Contains(w.opened("machines", leads.shownAs()), "Role orchestrator, worker, from its start") &&
			strings.Contains(w.opened("machines", tests.shownAs()), "Role tester, from its start")
	})
	for m, want := range map[*machine]string{leads: "Max stories dynamic the usual value", tests: "Max stories 1 said by the machine when it joined"} {
		if said := w.opened("machines", m.shownAs()); !strings.Contains(said, want) {
			t.Errorf("the view of the machine does not say %q:\n%s", want, said)
		}
	}
}
