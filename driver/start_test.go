package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func bigBrief(t *testing.T, story string) Brief {
	t.Helper()
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	pol, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Skill: "coder", Worktree: true}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "satelle-2", Station: "code",
		Fields: map[string]string{"title": "Holder", "description": story}}
	return Brief{Factory: "press", Policy: pol, Control: repo, Item: it, Station: "code", Worktree: "/wt/sto_12345678", Situation: Resume,
		LogTail: "last line", Findings: []Failure{{Gate: "unit", Findings: []factory.Finding{{ID: "TestX", Text: "boom"}}}}}
}

func TestAC3AC6APromptOver96KiBIsWholeAndMeasuredByPart(t *testing.T) {
	story := strings.Repeat("a line of a very large story section\n", (200<<10)/37+1) + "THE-LAST-STORY-LINE"
	prompt, start := bigBrief(t, story).Compose()
	if len(prompt) < 200<<10 || !strings.Contains(prompt, "THE-LAST-STORY-LINE") || !strings.HasSuffix(prompt, "never push main. If Satelle itself is in the way, say so in your last message and end without done.\n") ||
		strings.Contains(prompt, "context cut") {
		t.Fatalf("the prompt was cut: %d bytes, ends %q", len(prompt), prompt[len(prompt)-200:])
	}
	parts := map[string]int{}
	sum := 0
	for _, p := range start.Parts {
		parts[p.Name] = p.Bytes
		sum += p.Bytes
	}
	if start.Total != len(prompt) || sum != start.Total {
		t.Fatalf("parts %v sum to %d, total %d, prompt %d", start.Parts, sum, start.Total, len(prompt))
	}
	for _, name := range []string{kernel.PartConstitution, kernel.PartPrinciples, kernel.PartSkill, kernel.PartStory, kernel.PartFindings, kernel.PartResume, kernel.PartRest} {
		if parts[name] <= 0 {
			t.Errorf("part %s not measured: %v", name, start.Parts)
		}
	}
	if parts[kernel.PartStory] < len(story) || start.Largest(1)[0].Name != kernel.PartStory {
		t.Fatalf("story part %d for a %d-byte section", parts[kernel.PartStory], len(story))
	}
}

func TestAC4AnAgentsMaxArgBytesSendsTheStartByFile(t *testing.T) {
	const ctx = "/srv/factory/.satelle/runtime/sessions/sto_1-1/context.md"
	prompt := strings.Repeat("x", 5000)
	agent := kernel.Agent{Launch: []string{"agy", "-p", "{prompt}"}}
	head := kernel.Launcher{Name: kernel.Headless}
	fit := FitLaunch(head, agent, Vars{}, prompt, ctx, nil, nil)
	if fit.Delivery != "" || fit.Plan.Start[2] != prompt || fit.Exec <= len(prompt) {
		t.Fatalf("a 5000-byte prompt under the built-in value: %+v", fit.Delivery)
	}
	limit := 4096
	agent.MaxArgBytes = &limit
	fit = FitLaunch(head, agent, Vars{}, prompt, ctx, nil, nil)
	if fit.Delivery != "prompt by file: 5000 bytes over max_arg_bytes 4096" || !strings.Contains(fit.Plan.Start[2], kernel.PromptFileLabel+ctx) || fit.Refused != "" {
		t.Fatalf("over max_arg_bytes: %q %q", fit.Delivery, fit.Plan.Start[2])
	}
}

func TestAC4ArgvAndEnvironmentOverARGMAXSendTheStartByFileOrRefuseIt(t *testing.T) {
	argMax, known := kernel.HostArgMax()
	if !known {
		t.Fatalf("ARG_MAX is known on Linux")
	}
	const ctx = "/srv/factory/.satelle/runtime/sessions/sto_1-1/context.md"
	roomy := 64 << 20
	agent := kernel.Agent{Launch: []string{"agy", "-p", "{prompt}"}, MaxArgBytes: &roomy}
	prompt := strings.Repeat("x", argMax.Bytes/2)
	environ := []string{"BULK=" + strings.Repeat("e", argMax.Bytes/2+1024)}
	fit := FitLaunch(kernel.Launcher{Name: kernel.Headless}, agent, Vars{}, prompt, ctx, nil, environ)
	if !strings.HasPrefix(fit.Delivery, "prompt by file: argv and environment ") || !strings.Contains(fit.Delivery, "over ARG_MAX") ||
		!strings.Contains(fit.Plan.Start[2], kernel.PromptFileLabel) || fit.Refused != "" || fit.Exec > argMax.Bytes {
		t.Fatalf("argv and environment over ARG_MAX: %q refused %q exec %d", fit.Delivery, fit.Refused, fit.Exec)
	}
	environ = []string{"BULK=" + strings.Repeat("e", argMax.Bytes)}
	fit = FitLaunch(kernel.Launcher{Name: kernel.Headless}, agent, Vars{}, prompt, ctx, nil, environ)
	if !strings.Contains(fit.Refused, "over ARG_MAX") || !strings.Contains(fit.Refused, "with the prompt by file") {
		t.Fatalf("even the pointer launch is over ARG_MAX, yet not refused: %+v", fit.Refused)
	}
}

func TestAC5APerformerOverMaxPromptBytesIsDroppedAndSelectionGoesOn(t *testing.T) {
	p := pool()
	small := 1000
	a := p.Agents["a"]
	a.MaxPromptBytes = &small
	p.Agents["a"] = a
	s := &factory.State{Authority: kernel.Authority{"a": {Roles: []string{"developer"}}, "b": {Roles: []string{"developer"}}}}
	it := &factory.Item{ID: "sto_1", Workflow: "delivery", Station: "code"}
	p.Workflows = map[string]kernel.Flow{"delivery": {}}
	st := kernel.Station{Task: "code", Risk: "high", Role: "developer", Worktree: true}
	fits := func(name string) string { return p.Agents[name].OverPrompt(5000) }
	sel, _ := SelectSized(p, s, it, st, nil, func([]string) bool { return true }, nil, fits)
	if sel.Chosen != "b" {
		t.Fatalf("chose %q: %s", sel.Chosen, sel.Why)
	}
	for _, c := range sel.Candidates {
		if c.Agent == "a" && (!c.OverLimit || c.Dropped != "start 5000 bytes over max_prompt_bytes 1000") {
			t.Fatalf("a: %+v", c)
		}
	}
	if overLimitOnly(p, st, sel) {
		t.Fatal("another agent took it, yet the item would hold")
	}
	for name, agent := range p.Agents {
		agent.MaxPromptBytes = &small
		p.Agents[name] = agent
	}
	sel, _ = SelectSized(p, s, it, st, nil, func([]string) bool { return true }, nil, fits)
	if sel.Chosen != "" || !overLimitOnly(p, st, sel) {
		t.Fatalf("no agent fits, yet %+v", sel)
	}
	s.Authority = kernel.Authority{}
	p.Agents["b"] = kernel.Agent{Family: "x", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"b"}}
	sel, _ = SelectSized(p, s, it, st, nil, func([]string) bool { return true }, nil, fits)
	if sel.Chosen != "" || overLimitOnly(p, st, sel) {
		t.Fatalf("an agent that fits waits for its principal, yet the item would hold: %+v", sel)
	}
}
