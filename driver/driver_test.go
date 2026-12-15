package driver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func pool() *kernel.Process {
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{
		"a":      {Family: "x", Cost: "medium", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"a"}},
		"b":      {Family: "x", Cost: "medium", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"b"}},
		"cheap":  {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "low", Launch: []string{"cheap"}},
		"gone":   {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"gone"}},
		"busy":   {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", MaxParallel: 1, Launch: []string{"busy"}},
		"judge":  {Family: "y", SuitedTo: []string{"review"}, MaxRisk: "high", Launch: []string{"judge"}},
		"person": {Family: "x", Cost: "low", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"person"}},
	}
	return p
}

func TestSelectFollowsTheRule(t *testing.T) {
	p := pool()
	s := &factory.State{Authority: kernel.Authority{
		"a": {Roles: []string{"developer"}}, "b": {Roles: []string{"developer"}}, "cheap": {Roles: []string{"developer"}},
		"gone": {Roles: []string{"developer"}}, "busy": {Roles: []string{"developer"}}, "judge": {Roles: []string{"reviewer"}},
		"person": {Roles: []string{"developer"}, Person: true},
	}, Events: []factory.Event{{Sequence: 7, Operation: factory.OpSelected, Evidence: `{"chosen":"a"}`}}}
	installed := func(argv []string) bool { return argv[0] != "gone" }
	st := kernel.Station{Task: "code", Risk: "medium", Role: "developer", Worktree: true}
	sel := Select(p, s, "code", st, map[string]int{"busy": 1}, installed)
	// cheap is below the risk, gone is not installed, busy is at its limit,
	// person is a person; a and b tie on cost and a was used last.
	if sel.Chosen != "b" || !strings.Contains(sel.Why, "least recently used") {
		t.Fatalf("chose %q: %s", sel.Chosen, sel.Why)
	}
	why := map[string]string{}
	for _, c := range sel.Candidates {
		why[c.Agent] = c.Dropped
	}
	for agent, want := range map[string]string{"cheap": "max_risk", "gone": "not installed", "busy": "max_parallel", "judge": "not suited", "person": "no agent principal"} {
		if !strings.Contains(why[agent], want) {
			t.Errorf("%s dropped for %q, want %q", agent, why[agent], want)
		}
	}
	// Low risk: the cheapest eligible wins.
	if sel := Select(p, s, "code", kernel.Station{Task: "code", Role: "developer"}, nil, installed); sel.Chosen != "busy" && sel.Chosen != "cheap" {
		t.Fatalf("low risk chose %q", sel.Chosen)
	}
	// Pinned, and a role nobody suited holds: a wait, never another agent.
	if sel := Select(p, s, "code", kernel.Station{Agent: "judge", Role: "reviewer"}, nil, installed); sel.Chosen != "judge" || sel.Why != "pinned by the station" {
		t.Fatalf("pinned: %+v", sel)
	}
	if sel := Select(p, s, "code", kernel.Station{Task: "code", Role: "planner"}, nil, installed); sel.Chosen != "" || !strings.Contains(sel.Why, "lacks role planner") {
		t.Fatalf("no role: %+v", sel)
	}
}

func TestChooseAndResolveLaunchers(t *testing.T) {
	p := &kernel.Process{}
	p.Launchers = map[string]any{"default": "hc", "fallback": "headless",
		"hc": []any{"hc", "run", "--bg", "--name", "{session}", "--cwd", "{dir}", "{launch}"}}
	set, err := p.LauncherSet()
	if err != nil {
		t.Fatal(err)
	}
	agent := kernel.Agent{Launch: []string{"claude", "-p", "{prompt}", "--settings", "{settings}"}}
	v := Vars{Prompt: "do it", Settings: "/s.json", Session: "sto_1-2", Dir: "/wt"}
	env := []string{"SATELLE_ITEM=sto_1", "SATELLE_EPOCH=2"}
	l, fb, why := Choose(set, agent, func([]string) bool { return true })
	plan := Resolve(l, agent, v, env)
	want := "hc run --bg --name sto_1-2 --cwd /wt env SATELLE_ITEM=sto_1 SATELLE_EPOCH=2 claude -p do it --settings /s.json"
	if why != "" || fb.Name != kernel.Headless || strings.Join(plan.Start, " ") != want {
		t.Fatalf("hc plan %q (%s)", plan.Start, why)
	}
	l, _, why = Choose(set, agent, func(argv []string) bool { return argv[0] != "hc" })
	if plan := Resolve(l, agent, v, env); l.Name != kernel.Headless || !strings.Contains(why, "not installed") ||
		strings.Join(plan.Start, " ") != "claude -p do it --settings /s.json" {
		t.Fatalf("fallback %q (%s)", plan.Start, why)
	}
	agent.Launcher = kernel.Headless
	if l, _, _ := Choose(set, agent, func([]string) bool { return true }); l.Name != kernel.Headless {
		t.Fatal("the agent's own launcher wins")
	}
}

func TestDetachedSessionLivesWhileItsProbeSaysSo(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "alive")
	plan := Plan{Launcher: "bg", Start: []string{"sh", "-c", "touch " + mark}, Alive: []string{"test", "-e", mark}}
	p, err := start(context.Background(), plan, dir, nil, os.Stderr)
	if err != nil || !p.detached() || !p.lives(context.Background()) {
		t.Fatalf("started: %v", err)
	}
	os.Remove(mark)
	if p.lives(context.Background()) {
		t.Fatal("lives after its probe failed")
	}
	if _, err := start(context.Background(), Plan{Start: []string{"false"}, Alive: []string{"true"}}, dir, nil, os.Stderr); err == nil {
		t.Fatal("a failed start command started")
	}
	h, err := start(context.Background(), Plan{Start: []string{"sh", "-c", "exit 0"}}, dir, nil, os.Stderr)
	if err != nil || h.detached() {
		t.Fatal(err)
	}
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		t.Fatal("a headless session was not waited for")
	}
}

func TestPromptUsesTheShapeAndFindings(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{
		"code": {Task: "code", Risk: "medium", Worktree: true, Scope: kernel.Scope{Write: []string{"src/**"}, Deny: []string{".satelle/**"}},
			Commands: []string{"test"}, Gates: []string{"scope"}},
	}}}
	pol.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"test": "go test ./..."}}}
	pol.Shapes = map[string]kernel.Shape{"story": {Criteria: "Acceptance criteria", Sections: []kernel.Section{{Heading: "Description"}, {Heading: "Acceptance criteria"}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code",
		Fields:   map[string]string{"title": "Holder", "description": "As an operator, I want x.", "acceptance-criteria": "1. raw", "notes": "extra", "body": "whole body"},
		Criteria: []factory.Criterion{{ID: "AC1", Text: "Given a, when b, then c."}}, Tags: []string{"surface:cli"}, Category: "feature"}
	b := Brief{Factory: "demo", Policy: pol, Control: t.TempDir(), Item: it, Station: "code", Worktree: "/wt/sto_12345678", Situation: Rework,
		Findings: []Failure{{Gate: "unit", Findings: []factory.Finding{{ID: "TestX", Text: "boom"}}, Tail: "FAIL TestX"}}}
	out := b.Prompt()
	d, ac, notes := strings.Index(out, "### Description"), strings.Index(out, "### Acceptance criteria"), strings.Index(out, "### Notes")
	if d < 0 || ac < d || notes < ac {
		t.Fatalf("sections out of shape order:\n%s", out)
	}
	for _, want := range []string{"AC1: Given a, when b, then c.", "Category: feature. Tags: surface:cli.", "Situation: rework", "unit: TestX: boom",
		"FAIL TestX", "test: go test ./...", "\"src/**\"", "Never write \".satelle/**\"", "satelle push", "story/sto_12345678"} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(out, "1. raw") || strings.Contains(out, "whole body") {
		t.Fatalf("the raw criteria or body repeated:\n%s", out)
	}
	if b.Prompt() != out {
		t.Fatal("the prompt is not deterministic")
	}
}
