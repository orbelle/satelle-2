package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAC1AC3AC5ValidateWarnsOfAHeadlessClaudeThatCannotRunCommandsUntilAccepted(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, _ := appliedRepo(t, c)
	agents := filepath.Join(project, "agents.toml")
	launch := func(argv string) {
		t.Helper()
		writeFile(t, agents, "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = "+argv+"\n")
	}
	launch(`["claude", "-p", "{prompt}", "--permission-mode", "acceptEdits", "--settings", "{settings}"]`)
	out := c.expect(0, repo, "validate")
	key := advisoryKey(t, out, "headless-permission-mode")
	if key != "headless-permission-mode@.satelle/agents.toml:agents.claude.launch.permission-mode=acceptEdits" {
		t.Fatalf("AC1: key %q", key)
	}
	for _, want := range []string{`agent "claude"`, "--permission-mode acceptEdits", "headless sessions cannot run the station's commands",
		"repair: use --permission-mode auto with --output-format stream-json --verbose"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: validate lacks %q:\n%s", want, out)
		}
	}
	c.expect(0, repo, "advisory", "accept", key, "--why", "this agent only edits")
	if out := c.expect(0, repo, "validate"); strings.Contains(out, "headless-permission-mode") || !strings.Contains(out, "more accepted by the owner") {
		t.Fatalf("AC5: an accepted advisory is reported again:\n%s", out)
	}
	launch(`["claude", "-p", "{prompt}"]`)
	if out := c.expect(0, repo, "validate"); advisoryKey(t, out, "headless-permission-mode") != "headless-permission-mode@.satelle/agents.toml:agents.claude.launch.permission-mode=default" {
		t.Fatalf("AC1: no mode given:\n%s", out)
	}
	for _, argv := range []string{
		`["claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]`,
		`["claude", "--permission-mode", "acceptEdits", "{prompt}"]`,
	} {
		launch(argv)
		if out := c.expect(0, repo, "validate"); strings.Contains(out, "headless-permission-mode") {
			t.Errorf("AC3: %s:\n%s", argv, out)
		}
	}
}

func TestAC2AC5FactoryDoctorAgentsWarnsAtEachStationDispatchingAHeadlessClaude(t *testing.T) {
	f := newHostFixture(t)
	f.agents = func(body string) string {
		edited := strings.Replace(body, `"--permission-mode", "auto", "--output-format", "stream-json", "--verbose",`, `"--permission-mode", "acceptEdits",`, 1)
		if edited == body {
			t.Fatalf("the pack's claude launch is not the shipped one:\n%s", body)
		}
		return edited
	}
	repo := f.hubHost()
	got, out := f.satelle(repo, "factory", "doctor", "--agents")
	if got != 0 {
		t.Fatalf("doctor --agents: exit %d\n%s", got, out)
	}
	var stations []string
	for line := range strings.Lines(out) {
		if strings.Contains(line, "headless-permission-mode") {
			if !strings.HasPrefix(line, "warn") || !strings.Contains(line, "dispatches agent claude") || !strings.Contains(line, "--permission-mode acceptEdits") {
				t.Errorf("AC2: %s", line)
			}
			_, rest, _ := strings.Cut(line, "station ")
			station, _, _ := strings.Cut(rest, ":")
			stations = append(stations, station)
		}
	}
	if len(stations) == 0 || !strings.Contains(strings.Join(stations, " "), "delivery/") {
		t.Fatalf("AC2: no station reported:\n%s", out)
	}
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) > 1 && !strings.HasPrefix(line, "factory doctor:") && fields[1] != "agent" {
			t.Errorf("--agents ran the %s check:\n%s", fields[1], out)
		}
	}
	f.expect(0, repo, "advisory", "accept", "headless-permission-mode@.satelle/agents.toml:agents.claude.launch.permission-mode=acceptEdits", "--why", "reviewed")
	if out := f.expect(0, repo, "factory", "doctor", "--agents"); strings.Contains(out, "headless-permission-mode") {
		t.Fatalf("AC5: an accepted advisory is reported again:\n%s", out)
	}
}
