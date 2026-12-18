package kernel

import (
	"slices"
	"strings"
	"testing"
)

func claudeAgent(launch ...string) Agent {
	return Agent{Harness: "claude", Family: "anthropic", Launch: launch}
}

func TestAC1HeadlessClaudeNamedModeBecomesAutoInPlace(t *testing.T) {
	for _, mode := range []string{"acceptEdits", "default", "plan", "dontAsk"} {
		got, change := claudeAgent("claude", "-p", "{prompt}", "--model", "{model}", "--permission-mode", mode, "--settings", "{settings}").HeadlessLaunch()
		want := []string{"claude", "-p", "{prompt}", "--model", "{model}", "--permission-mode", "auto", "--settings", "{settings}"}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: argv %q, want %q", mode, got, want)
		}
		if change == nil || *change != (ModeChange{Flag: "--permission-mode", Policy: mode, Used: "auto"}) {
			t.Fatalf("%s: change %+v", mode, change)
		}
	}
}

func TestAC1HeadlessClaudeEqualsFormAndPrintFlag(t *testing.T) {
	got, change := claudeAgent("claude", "--print", "--permission-mode=acceptEdits", "{prompt}").HeadlessLaunch()
	if want := []string{"claude", "--print", "--permission-mode=auto", "{prompt}"}; !slices.Equal(got, want) {
		t.Fatalf("argv %q, want %q", got, want)
	}
	if change == nil || change.Policy != "acceptEdits" || change.Used != "auto" {
		t.Fatalf("change %+v", change)
	}
}

func TestAC1HeadlessClaudeWithoutModeGetsAutoAtTheEnd(t *testing.T) {
	got, change := claudeAgent("claude", "-p", "{prompt}", "--settings", "{settings}").HeadlessLaunch()
	if want := []string{"claude", "-p", "{prompt}", "--settings", "{settings}", "--permission-mode", "auto"}; !slices.Equal(got, want) {
		t.Fatalf("argv %q, want %q", got, want)
	}
	if change == nil || change.Policy != "" || change.Used != "auto" {
		t.Fatalf("change %+v", change)
	}
	if line := change.Line(); !strings.Contains(line, "the driver replaced --permission-mode default (the launch names no mode) with auto") {
		t.Fatalf("line: %s", line)
	}
}

func TestAC1HeadlessClaudeWithoutModeGetsAutoBeforeTheOptionsEnd(t *testing.T) {
	got, _ := claudeAgent("claude", "-p", "--settings", "{settings}", "--", "{prompt}").HeadlessLaunch()
	if want := []string{"claude", "-p", "--settings", "{settings}", "--permission-mode", "auto", "--", "{prompt}"}; !slices.Equal(got, want) {
		t.Fatalf("argv %q, want %q", got, want)
	}
}

func TestAC1HeadlessClaudeEveryNamedModeIsReplaced(t *testing.T) {
	got, change := claudeAgent("claude", "-p", "--permission-mode", "auto", "{prompt}", "--permission-mode", "plan").HeadlessLaunch()
	if want := []string{"claude", "-p", "--permission-mode", "auto", "{prompt}", "--permission-mode", "auto"}; !slices.Equal(got, want) {
		t.Fatalf("argv %q, want %q", got, want)
	}
	if change == nil || change.Policy != "plan" {
		t.Fatalf("change %+v", change)
	}
}

func TestAC1HeadlessLaunchLeavesTheDeclarationUntouched(t *testing.T) {
	a := claudeAgent("claude", "-p", "{prompt}", "--permission-mode", "acceptEdits")
	a.HeadlessLaunch()
	if a.Launch[4] != "acceptEdits" {
		t.Fatalf("the agent's own launch changed: %q", a.Launch)
	}
}

func TestAC3HeadlessClaudeLaunchesKeptAsDeclared(t *testing.T) {
	for name, a := range map[string]Agent{
		"auto":                claudeAgent("claude", "-p", "{prompt}", "--permission-mode", "auto"),
		"auto equals":         claudeAgent("claude", "-p", "{prompt}", "--permission-mode=auto"),
		"bypassPermissions":   claudeAgent("claude", "-p", "{prompt}", "--permission-mode", "bypassPermissions"),
		"skip permissions":    claudeAgent("claude", "-p", "{prompt}", "--dangerously-skip-permissions"),
		"interactive":         claudeAgent("claude", "--permission-mode", "acceptEdits", "{prompt}"),
		"interactive no mode": claudeAgent("claude", "{prompt}"),
		"another harness":     {Harness: "agy", Launch: []string{"agy", "-p", "{prompt}", "--permission-mode", "acceptEdits"}},
		"unregistered":        {Harness: "fake", Launch: []string{"fake", "-p", "{prompt}"}},
	} {
		got, change := a.HeadlessLaunch()
		if !slices.Equal(got, a.Launch) || change != nil {
			t.Errorf("%s: argv %q change %+v, want %q unchanged", name, got, change, a.Launch)
		}
	}
}
