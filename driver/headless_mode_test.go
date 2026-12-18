package driver

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1ResolveRunsHeadlessClaudeInModeAutoThroughEveryLauncher(t *testing.T) {
	agent := kernel.Agent{Harness: "claude", Family: "anthropic", Model: "opus",
		Launch: []string{"claude", "-p", "{prompt}", "--model", "{model}", "--permission-mode", "acceptEdits", "--settings", "{settings}"}}
	v := Vars{Prompt: "work the story", Settings: "/s.json", Session: "sto_1-1", Model: "opus"}
	want := []string{"claude", "-p", "work the story", "--model", "opus", "--permission-mode", "auto", "--settings", "/s.json"}
	headless := Resolve(kernel.Launcher{Name: kernel.Headless}, agent, v, nil)
	if !slices.Equal(headless.Start, want) {
		t.Fatalf("headless argv %q, want %q", headless.Start, want)
	}
	if headless.Mode == nil || *headless.Mode != (kernel.ModeChange{Flag: "--permission-mode", Policy: "acceptEdits", Used: "auto"}) {
		t.Fatalf("headless mode %+v", headless.Mode)
	}
	tmux := kernel.Launcher{Name: "tmux", Start: []string{"tmux", "new", "-d", "-s", "{session}", "{launch}"}, Alive: []string{"tmux", "has", "-t", "{session}"}}
	held := Resolve(tmux, agent, v, []string{"SATELLE_ITEM=sto_1"})
	wrapped := append([]string{"tmux", "new", "-d", "-s", "sto_1-1", "env", "SATELLE_ITEM=sto_1"}, want...)
	if !slices.Equal(held.Start, wrapped) || held.Mode == nil || held.Mode.Policy != "acceptEdits" {
		t.Fatalf("launcher argv %q mode %+v, want %q", held.Start, held.Mode, wrapped)
	}
	fit := FitLaunch(kernel.Launcher{Name: kernel.Headless}, agent, v, "work the story", "/ctx.md", nil, nil)
	if !slices.Equal(fit.Plan.Start, want) || fit.Plan.Mode == nil {
		t.Fatalf("fit argv %q mode %+v", fit.Plan.Start, fit.Plan.Mode)
	}
}

func TestAC3ResolveKeepsAutoBypassAndInteractiveClaudeLaunches(t *testing.T) {
	v := Vars{Prompt: "p"}
	for _, launch := range [][]string{
		{"claude", "-p", "{prompt}", "--permission-mode", "auto"},
		{"claude", "-p", "{prompt}", "--permission-mode", "bypassPermissions"},
		{"claude", "--permission-mode", "acceptEdits", "{prompt}"},
	} {
		plan := Resolve(kernel.Launcher{Name: kernel.Headless}, kernel.Agent{Harness: "claude", Launch: launch}, v, nil)
		want := slices.Clone(launch)
		want[slices.Index(want, "{prompt}")] = "p"
		if !slices.Equal(plan.Start, want) || plan.Mode != nil {
			t.Errorf("argv %q mode %+v, want %q unchanged", plan.Start, plan.Mode, want)
		}
	}
}
