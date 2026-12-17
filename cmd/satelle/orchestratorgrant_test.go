package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const wantGrantCommand = "satelle principal add orchestrator --kind agent --roles orchestrator"

func clearAgentMarkers(t *testing.T) {
	t.Helper()
	for _, marker := range agentSessionMarkers {
		t.Setenv(marker, "")
	}
	t.Setenv("SATELLE_ITEM", "")
	t.Setenv("SATELLE_EPOCH", "")
}

func snapshotOf(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func holdsOrchestrator(s *factory.State, name string) bool {
	p, ok := s.Authority[name]
	return ok && !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole)
}

func TestAC1DoctorAdvisesTheMissingOrchestratorGrantWithTheCommandAPersonRuns(t *testing.T) {
	clearAgentMarkers(t)
	f, _, _ := flowRepo(t, 10)
	h := &factoryHost{state: snapshotOf(t, f)}
	checks := h.orchestratorChecks()
	if len(checks) != 1 {
		t.Fatalf("checks: %+v", checks)
	}
	c := checks[0]
	if c.Status != statusWarn || failed(checks) {
		t.Errorf("the missing grant is an advisory, never a failure: %+v", c)
	}
	for _, want := range []string{wantGrantCommand, "a person runs", "an agent session cannot run it", principalEnv + "=orchestrator"} {
		if !strings.Contains(c.Fix, want) {
			t.Errorf("fix %q lacks %q", c.Fix, want)
		}
	}
	if !strings.Contains(c.Detail, "role orchestrator") {
		t.Errorf("detail %q does not name the missing grant", c.Detail)
	}
	if !strings.Contains(strings.Join(h.personSteps([]hostCheck{c}), "\n"), wantGrantCommand) {
		t.Errorf("person steps lack %q", wantGrantCommand)
	}
}

func TestAC1TheCommandKeepsTheRolesAnAgentNamedOrchestratorHolds(t *testing.T) {
	clearAgentMarkers(t)
	f, _, _ := flowRepo(t, 10)
	if err := f.AddPrincipal("bob", orchestratorName, kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	grant, missing := orchestratorGrant(snapshotOf(t, f))
	if !missing || orchestratorCommand(grant) != "satelle principal add orchestrator --kind agent --roles developer,orchestrator" {
		t.Errorf("grant %v (%v): %s", grant, missing, orchestratorCommand(grant))
	}
}

func TestAC2SetupAtAPersonsTerminalAsksAndGrantsOnYes(t *testing.T) {
	clearAgentMarkers(t)
	f, _, _ := flowRepo(t, 10)
	var asked []string
	r := &setupRun{g: globals{dir: f.Dir, actor: "bob"}, h: &factoryHost{runtime: f.Dir}, ask: func(q string) bool {
		asked = append(asked, q)
		return true
	}}
	out, err := stdout(t, func() error { r.orchestrator(); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], wantGrantCommand) {
		t.Errorf("asked: %q", asked)
	}
	if !strings.Contains(out, "orchestrator: done: granted orchestrator") || r.failed {
		t.Errorf("setup output: %s", out)
	}
	if !holdsOrchestrator(snapshotOf(t, f), orchestratorName) {
		t.Errorf("the grant was not recorded")
	}
}

func TestAC2SetupAtAPersonsTerminalGrantsNothingOnNo(t *testing.T) {
	clearAgentMarkers(t)
	f, _, _ := flowRepo(t, 10)
	r := &setupRun{g: globals{dir: f.Dir, actor: "bob"}, h: &factoryHost{runtime: f.Dir}, ask: func(string) bool { return false }}
	out, _ := stdout(t, func() error { r.orchestrator(); return nil })
	if !strings.Contains(out, "orchestrator: skipped: not granted") || !strings.Contains(out, wantGrantCommand) {
		t.Errorf("setup output: %s", out)
	}
	if _, ok := snapshotOf(t, f).Authority[orchestratorName]; ok {
		t.Errorf("a no granted the principal")
	}
}

func TestAC2SetupWithNoTerminalOrInAnAgentSessionOnlyPrintsTheCommand(t *testing.T) {
	clearAgentMarkers(t)
	if setupAsker(false, strings.NewReader("y\n")) != nil {
		t.Errorf("setup with no terminal asks")
	}
	if ask := setupAsker(true, strings.NewReader("yes\n")); ask == nil {
		t.Errorf("a person at a terminal is not asked")
	} else if _, err := stdout(t, func() error {
		if !ask("grant?") {
			t.Errorf("yes was not read as yes")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	if setupAsker(true, strings.NewReader("y\n")) != nil {
		t.Errorf("an agent session at a terminal is asked")
	}
	clearAgentMarkers(t)
	f, _, _ := flowRepo(t, 10)
	r := &setupRun{g: globals{dir: f.Dir, actor: "bob"}, h: &factoryHost{runtime: f.Dir}}
	out, _ := stdout(t, func() error { r.orchestrator(); return nil })
	for _, want := range []string{"orchestrator: skipped:", wantGrantCommand, "a person runs", "an agent session cannot run it"} {
		if !strings.Contains(out, want) {
			t.Errorf("setup output %q lacks %q", out, want)
		}
	}
	if _, ok := snapshotOf(t, f).Authority[orchestratorName]; ok {
		t.Errorf("setup with no terminal granted the principal")
	}
}

func TestAC3TheRefusalOfAnAgentSessionWithNoPrincipalNamesThePersonsCommand(t *testing.T) {
	_, err := sessionPrincipal(&factory.State{}, "CLAUDECODE", "", "", "", 0)
	if err == nil {
		t.Fatal("an agent session with no principal was not refused")
	}
	for _, want := range []string{"no declared principal", "a person runs satelle principal add NAME --kind agent --roles orchestrator", "an agent session cannot run it", principalEnv + "=NAME"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v lacks %q", err, want)
		}
	}
}

func TestAC4NeitherDoctorNorSetupMentionsAGrantThatExists(t *testing.T) {
	clearAgentMarkers(t)
	f, _, _ := orchestratedRepo(t)
	h := &factoryHost{state: snapshotOf(t, f), runtime: f.Dir}
	if checks := h.orchestratorChecks(); len(checks) != 0 {
		t.Errorf("doctor mentions a held grant: %+v", checks)
	}
	if steps := strings.Join(h.personSteps(nil), "\n"); strings.Contains(steps, "principal add") {
		t.Errorf("person steps mention a held grant: %s", steps)
	}
	r := &setupRun{g: globals{dir: f.Dir, actor: "bob"}, h: h, ask: func(string) bool {
		t.Errorf("setup asked about a held grant")
		return false
	}}
	out, _ := stdout(t, func() error { r.orchestrator(); return nil })
	if out != "" {
		t.Errorf("setup mentions a held grant: %q", out)
	}
}
