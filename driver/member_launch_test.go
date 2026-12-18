package driver

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AC6ClaudeSessionsInAMemberWorktreeLoadOnlyUserAndLocalSettings(t *testing.T) {
	claude := kernel.Agent{Harness: "claude", Family: "anthropic",
		Launch: []string{"claude", "-p", "{prompt}", "--permission-mode", "auto", "--settings", "{settings}"}}
	v := Vars{Prompt: "work the story", Settings: "/rt/claude-settings.json", Session: "sto_1-1", Dir: "/wt/sto_1"}
	tmux := kernel.Launcher{Name: "tmux", Start: []string{"tmux", "new", "-d", "-s", "{session}", "{launch}"}, Alive: []string{"tmux", "has", "-t", "{session}"}}
	headless := kernel.Launcher{Name: kernel.Headless}

	memberArgv := []string{"claude", "--setting-sources", "user,local", "-p", "work the story", "--permission-mode", "auto", "--settings", "/rt/claude-settings.json"}
	for _, l := range []kernel.Launcher{headless, tmux} {
		plan := FitLaunch(l, memberAgent(claude, "id4me-azure"), v, "work the story", "/ctx.md", nil, nil).Plan
		at := slices.Index(plan.Start, "claude")
		if at < 0 || !slices.Equal(plan.Start[at:], memberArgv) {
			t.Errorf("AC1 %s: member argv %q, want it to end %q", l.Name, plan.Start, memberArgv)
		}
	}

	controlArgv := []string{"claude", "-p", "work the story", "--permission-mode", "auto", "--settings", "/rt/claude-settings.json"}
	if plan := FitLaunch(headless, memberAgent(claude, "self"), v, "work the story", "/ctx.md", nil, nil).Plan; !slices.Equal(plan.Start, controlArgv) {
		t.Errorf("AC1: control argv %q, want it unchanged %q", plan.Start, controlArgv)
	}

	own := claude
	own.Launch = []string{"claude", "--setting-sources", "user,project,local", "-p", "{prompt}", "--setting-sources=project", "--settings", "{settings}", "--", "--setting-sources"}
	plan := Resolve(headless, memberAgent(own, "app"), v, nil)
	want := []string{"claude", "--setting-sources", "user,local", "-p", "work the story", "--settings", "/rt/claude-settings.json", "--permission-mode", "auto", "--", "--setting-sources"}
	if !slices.Equal(plan.Start, want) {
		t.Errorf("AC1: a template's own setting sources %q, want %q", plan.Start, want)
	}

	agy := kernel.Agent{Harness: "agy", Launch: []string{"agy", "--prompt", "{prompt}"}}
	if got := memberAgent(agy, "app").Launch; strings.Join(got, " ") != "agy --prompt {prompt}" {
		t.Errorf("another harness's launch changed: %q", got)
	}
	if !slices.Equal(claude.Launch, []string{"claude", "-p", "{prompt}", "--permission-mode", "auto", "--settings", "{settings}"}) {
		t.Errorf("the pool's agent was changed in place: %q", claude.Launch)
	}
}
