package kernel

import (
	"strings"
	"testing"
)

func headlessProcess(launch ...string) Process {
	return Process{AgentDeclarations: AgentDeclarations{Agents: map[string]Agent{"writer": {Harness: "claude", Family: "anthropic", Launch: launch}}}}
}

func TestAC1HeadlessClaudeWithoutACommandModeIsAnAdvisory(t *testing.T) {
	for mode, launch := range map[string][]string{
		"acceptEdits": {"claude", "-p", "{prompt}", "--permission-mode", "acceptEdits", "--settings", "{settings}"},
		"default":     {"claude", "-p", "{prompt}", "--permission-mode", "default"},
		"plan":        {"claude", "--print", "{prompt}", "--permission-mode=plan"},
	} {
		ds := headlessProcess(launch...).diagnoseHeadlessPermissions()
		if len(ds) != 1 {
			t.Fatalf("%s: %v", mode, ds)
		}
		d := ds[0]
		if d.Severity != SeverityWarning || d.Code() != HeadlessPermissionCode || d.File != agentFile || d.Location != "agents.writer.launch.permission-mode="+mode {
			t.Errorf("%s: %+v", mode, d)
		}
		for _, want := range []string{`agent "writer"`, "--permission-mode " + mode, "headless sessions cannot run the station's commands"} {
			if !strings.Contains(d.Message, want) {
				t.Errorf("%s: message lacks %q: %s", mode, want, d.Message)
			}
		}
		if !strings.Contains(d.Suggestion, "--permission-mode auto with --output-format stream-json --verbose") {
			t.Errorf("%s: repair %q", mode, d.Suggestion)
		}
	}
	ds := headlessProcess("claude", "-p", "{prompt}").diagnoseHeadlessPermissions()
	if len(ds) != 1 || ds[0].Location != "agents.writer.launch.permission-mode=default" || !strings.Contains(ds[0].Message, "no --permission-mode (mode default)") {
		t.Fatalf("none given: %v", ds)
	}
	if ds := headlessProcess("claude", "-p", "{prompt}", "--permission-mode", "plan").Diagnose(nil); !hasCode(ds, HeadlessPermissionCode) {
		t.Fatalf("Diagnose does not report it: %v", ds)
	}
}

func TestAC3InteractiveOrCommandModeClaudeIsNoAdvisory(t *testing.T) {
	for name, launch := range map[string][]string{
		"auto":         {"claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"},
		"auto=":        {"claude", "-p", "{prompt}", "--permission-mode=auto"},
		"bypass":       {"claude", "-p", "{prompt}", "--permission-mode", "bypassPermissions"},
		"skip":         {"claude", "-p", "{prompt}", "--dangerously-skip-permissions"},
		"interactive":  {"claude", "--permission-mode", "acceptEdits", "{prompt}"},
		"interactive0": {"claude"},
	} {
		if ds := headlessProcess(launch...).diagnoseHeadlessPermissions(); len(ds) != 0 {
			t.Errorf("%s: %v", name, ds)
		}
	}
	p := Process{AgentDeclarations: AgentDeclarations{Agents: map[string]Agent{"reviewer": {Harness: "agy", Family: "google", Launch: []string{"agy", "-p", "{prompt}"}}}}}
	if ds := p.diagnoseHeadlessPermissions(); len(ds) != 0 {
		t.Errorf("another harness: %v", ds)
	}
}

func hasCode(ds Diagnostics, code string) bool {
	for _, d := range ds {
		if d.Code() == code {
			return true
		}
	}
	return false
}
