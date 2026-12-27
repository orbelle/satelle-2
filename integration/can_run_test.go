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
	person.makeFactory("trial", map[string]string{
		"satelle.toml":         settings("trial", "items = 1\nwork_grace = \"0s\""),
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"add\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": strings.Replace(rules, "[gates.neat]\n", "[gates.neat]\nrole = \"tester\"\n", 1) +
			"[can_run]\nroles = [\"orchestrator\", \"worker\", \"tester\"]\ndefault = \"worker\"\n",
	})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("containers")

	leads := w.container("leads", key, "SATELLE_CAN_RUN=orchestrator,worker")
	w.await("the container that can orchestrate is prime", func() bool { return leads.status().prime() })
	if said := leads.ok("status"); !strings.Contains(said, "this machine: orchestrator, ") || !strings.Contains(said, "can run orchestrator, worker") {
		t.Errorf("status does not say what the container is and can run:\n%s", said)
	}
	id := w.client().raises(map[string]any{"key": "one", "title": "one", "text": "Do it\nmake one made | changed", "repository": "trial"})
	w.await("the gate waits for a machine for tests", func() bool {
		return strings.Contains(leads.ok("status"), "waits for a machine that can run tester: gate neat")
	})
	step := "first on " + leads.worker()
	if did := leads.doers(id); !slices.Equal(did, []string{step}) {
		t.Errorf("without a machine for tests these were started: %q", did)
	}

	tests := w.container("tests", key, "SATELLE_CAN_RUN=tester")
	w.await("the story ends", func() bool { return leads.ended(id) })
	if did, want := leads.doers(id), []string{step, "first neat on " + tests.worker()}; !slices.Equal(did, want) {
		t.Errorf("these were started: %q, and not %q", did, want)
	}
	w.await("the views of the machines say what each can run", func() bool {
		return strings.Contains(w.opened("machines", leads.shownAs()), "Can run orchestrator, worker, from its start") &&
			strings.Contains(w.opened("machines", tests.shownAs()), "Can run tester, from its start")
	})
}
