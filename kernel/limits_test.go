package kernel

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

func bytesOf(n int) *int { return &n }

func limitedAgent(arg, prompt *int) Agent {
	return Agent{Harness: "claude", Family: "anthropic", Launch: []string{"claude", "-p", "{prompt}"}, MaxArgBytes: arg, MaxPromptBytes: prompt}
}

func TestAC1ByteLimitsMustBePositiveIntegers(t *testing.T) {
	p := Process{AgentDeclarations: AgentDeclarations{Agents: map[string]Agent{
		"zero":     limitedAgent(bytesOf(0), nil),
		"negative": limitedAgent(nil, bytesOf(-5)),
		"fine":     limitedAgent(bytesOf(4096), bytesOf(200000)),
	}}}
	ds := p.Diagnose(nil)
	found := map[string]Diagnostic{}
	for _, d := range ds.Errors() {
		if strings.Contains(d.Location, "max_") {
			found[d.Location] = d
		}
	}
	if len(found) != 2 {
		t.Fatalf("want two limit errors, got %v", found)
	}
	for loc, agent := range map[string]string{"agents.zero.max_arg_bytes": "zero", "agents.negative.max_prompt_bytes": "negative"} {
		d, ok := found[loc]
		if !ok || d.File != ".satelle/agents.toml" || !strings.Contains(d.Message, "agent "+agent) ||
			!strings.Contains(d.Message, "positive integer") || !strings.Contains(d.Suggestion, "positive whole number of bytes") {
			t.Fatalf("%s: %+v", loc, d)
		}
	}
	if !strings.Contains(found["agents.zero.max_arg_bytes"].Suggestion, "the host's built-in value") ||
		!strings.Contains(found["agents.negative.max_prompt_bytes"].Suggestion, "no prompt limit") {
		t.Fatalf("the repair does not say what removing the key means: %v", found)
	}
	for _, v := range []any{1.5, "lots", true, int64(0), int64(-1)} {
		if d, bad := ByteLimitDiagnostic("a", KeyMaxArgBytes, v); !bad || d.Severity != SeverityError || !strings.Contains(d.Message, "agent a") {
			t.Fatalf("%#v accepted: %+v", v, d)
		}
	}
	if _, bad := ByteLimitDiagnostic("a", KeyMaxPromptBytes, int64(1)); bad {
		t.Fatal("a positive integer refused")
	}
	if l := p.Agents["fine"].ArgLimit(); l.Bytes != 4096 || l.Origin != OriginDeclared {
		t.Fatalf("declared max_arg_bytes: %+v", l)
	}
	if l, ok := p.Agents["fine"].PromptLimit(); !ok || l.Bytes != 200000 || l.Origin != OriginDeclared {
		t.Fatalf("declared max_prompt_bytes: %+v", l)
	}
}

func TestAC1UnsetLimitsAreTheHostsBuiltInValue(t *testing.T) {
	a := limitedAgent(nil, nil)
	if l := a.ArgLimitOn("linux"); l.Bytes != 98304 || l.Origin != OriginBuiltin || !strings.Contains(l.Source, "MAX_ARG_STRLEN 131072") {
		t.Fatalf("linux: %+v", l)
	}
	for _, goos := range []string{"darwin", "windows"} {
		if l := a.ArgLimitOn(goos); l.Bytes != 24576 || l.Origin != OriginUnverified || l.Bytes >= 32767 {
			t.Fatalf("%s: %+v", goos, l)
		}
	}
	if _, ok := a.PromptLimit(); ok {
		t.Fatal("an unset max_prompt_bytes is a limit")
	}
	if over := a.OverPrompt(10 << 20); over != "" {
		t.Fatalf("an unset max_prompt_bytes refused a start: %s", over)
	}
}

func TestAC2BuiltinLimitsCarryTheirSource(t *testing.T) {
	table := BuiltinLimits()
	if len(table) != 2 {
		t.Fatalf("only verified values are built in: %+v", table)
	}
	linux, ok := Builtin("linux")
	if !ok || linux.Limit != "MAX_ARG_STRLEN" || linux.Bytes != 131072 || !strings.Contains(linux.Source, "measured 2026-12-16") {
		t.Fatalf("linux: %+v", linux)
	}
	grok, ok := Builtin("grok")
	if !ok || grok.Limit != "--system-prompt-file" || grok.Bytes != 512<<10 || !strings.Contains(grok.Source, "documented") {
		t.Fatalf("grok: %+v", grok)
	}
	for _, unverified := range []string{"darwin", "windows", "claude", "agy", "pi"} {
		if _, ok := Builtin(unverified); ok {
			t.Fatalf("%s has a built-in value before it is verified", unverified)
		}
	}
}

func TestAC4PromptGoesByFileOverTheAgentsMaxArgBytes(t *testing.T) {
	launch := []string{"agy", "--prompt={prompt}"}
	prompt := strings.Repeat("x", 3000)
	if file, pointer := PromptPlan(launch, prompt, 4096); file || pointer {
		t.Fatal("a prompt under max_arg_bytes went by file")
	}
	if file, pointer := PromptPlan(launch, prompt, 2048); !file || !pointer {
		t.Fatal("a prompt over max_arg_bytes went inline")
	}
	if got := PromptByFile(PromptArgBytes(launch, prompt), 2048); got != "prompt by file: 3009 bytes over max_arg_bytes 2048" {
		t.Fatalf("evidence %q", got)
	}
	if n := ExecBytes([]string{"ab"}, []string{"K=v"}); n != 3+4+2*8 {
		t.Fatalf("exec bytes %d", n)
	}
	if l, ok := HostArgMax(); ok && (l.Bytes < 128<<10 || l.Origin != OriginHost) {
		t.Fatalf("host ARG_MAX %+v", l)
	}
}

func TestAC3StartPartsSumToTheTotal(t *testing.T) {
	var s Start
	s.Add(PartConstitution, 500)
	s.Add(PartSkill, 300)
	s.Add(PartStory, 4000)
	s.Add(PartSkill, 0)
	s.Finish(5000)
	sum := 0
	for _, p := range s.Parts {
		sum += p.Bytes
	}
	if s.Total != 5000 || sum != 5000 || s.Parts[len(s.Parts)-1] != (StartPart{PartRest, 200}) {
		t.Fatalf("%+v", s)
	}
	if got := DescribeParts(s.Largest(3)); got != "story 4000, constitution 500, skill 300" {
		t.Fatalf("largest: %s", got)
	}
	if got := s.Refusal("start 5000 bytes over max_prompt_bytes 100"); got != "start 5000 bytes over max_prompt_bytes 100 (largest parts: story 4000, constitution 500, skill 300)" {
		t.Fatalf("refusal: %s", got)
	}
}

func fitProcess(claude, gemini, roomy *int) Process {
	return Process{
		Repository: Repository{Members: map[string]Member{"m": {DefaultWorkflow: "box"}, "other": {}}},
		AgentDeclarations: AgentDeclarations{
			Agents: map[string]Agent{
				"claude": {Harness: "claude", Family: "anthropic", SuitedTo: []string{"code"}, Launch: []string{"claude"}, MaxPromptBytes: claude},
				"gemini": {Harness: "agy", Family: "google", Launch: []string{"agy"}, MaxPromptBytes: gemini},
				"roomy":  {Harness: "pi", Family: "other", SuitedTo: []string{"code"}, Launch: []string{"pi"}, MaxPromptBytes: roomy},
				"idle":   {Harness: "pi", Family: "other", SuitedTo: []string{"docs"}, Launch: []string{"pi"}, MaxPromptBytes: bytesOf(1)},
			},
			Rosters: map[string][]string{"reviewers": {"gemini"}},
		},
		GateDeclarations: GateDeclarations{Gates: map[string]Gate{"judge": {Kind: "judge", Roster: "reviewers", Skill: "review"}}},
		Workflows: map[string]Flow{"box": {Name: "box", Start: "code", Stations: map[string]Station{
			"code":   {Task: "code", Skill: "coder", Next: "review"},
			"review": {Gates: []string{"judge"}, Next: "done"},
			"done":   {Terminal: true},
		}}},
		Constitutions: map[string]Constitution{
			"constitution.md":           {File: ".satelle/constitution.md", Size: 3000, Text: "factory"},
			"members/m/constitution.md": {File: ".satelle/members/m/constitution.md", Member: "m", Size: 2000, Text: "member"},
		},
	}
}

func fitFiles() func(string) ([]byte, error) {
	files := map[string]string{
		"skills/coder.md":        "+++\nprinciples = [\"small\"]\n+++\n" + strings.Repeat("c", 1000),
		"principles/small.md":    strings.Repeat("p", 500),
		"skills/review/SKILL.md": strings.Repeat("r", 200),
	}
	return func(name string) ([]byte, error) {
		if text, ok := files[name]; ok {
			return []byte(text), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestAC7AConstitutionTooLargeForAnAgentThatReceivesItIsAnError(t *testing.T) {
	coder := len("+++\nprinciples = [\"small\"]\n+++\n") + 1000 + 500
	need := 3000 + 2000 + len(KernelPrinciplesPrompt()) + coder
	ds := fitProcess(bytesOf(need-1), bytesOf(10000), bytesOf(1<<20)).DiagnoseStartFit(fitFiles())
	errs := ds.Errors()
	if len(errs) != 1 {
		t.Fatalf("want one error, got %v", ds)
	}
	d := errs[0]
	if d.File != ".satelle/members/m/constitution.md" || d.Location != "agents.claude.max_prompt_bytes" ||
		!strings.Contains(d.Message, "agent claude") || !strings.Contains(d.Message, ".satelle/constitution.md (3000 bytes)") ||
		!strings.Contains(d.Message, ".satelle/members/m/constitution.md (2000 bytes)") || !strings.Contains(d.Message, "coder") ||
		!strings.Contains(d.Message, fmt.Sprintf("total %d bytes", need)) {
		t.Fatalf("error does not name the file, its bytes and the agent: %+v", d)
	}
	if ds := fitProcess(bytesOf(need), bytesOf(10000), bytesOf(1<<20)).DiagnoseStartFit(fitFiles()); ds.HasErrors() {
		t.Fatalf("a start that fits exactly is an error: %v", ds)
	}
}

func TestAC7ATightStartIsAnAcceptableAdvisory(t *testing.T) {
	reviewNeed := 3000 + 2000 + len(KernelPrinciplesPrompt()) + 200
	ds := fitProcess(nil, bytesOf(reviewNeed*4/3-1), bytesOf(1<<20)).DiagnoseStartFit(fitFiles())
	if ds.HasErrors() || len(ds.Warnings()) != 1 {
		t.Fatalf("want one tight-start advisory: %v", ds)
	}
	w := ds.Warnings()[0]
	key := "tight-start@.satelle/members/m/constitution.md:agents.gemini.max_prompt_bytes"
	if w.Code() != "tight-start" || w.Key() != key || !strings.Contains(w.Message, "agent gemini") {
		t.Fatalf("advisory %+v (%s)", w, w.Key())
	}
	if rest, n := ds.Unaccepted(func(k string) bool { return k == key }); n != 1 || len(rest) != 0 {
		t.Fatalf("accepting %s: %v %d", key, rest, n)
	}
	if ds := fitProcess(nil, bytesOf(reviewNeed*4/3+4), nil).DiagnoseStartFit(fitFiles()); len(ds) != 0 {
		t.Fatalf("a quarter left is not tight: %v", ds)
	}
}

func TestAC7NoConstitutionNoFitCheck(t *testing.T) {
	p := fitProcess(bytesOf(1), bytesOf(1), bytesOf(1))
	p.Constitutions = nil
	if ds := p.DiagnoseStartFit(func(string) ([]byte, error) { return nil, errors.New("absent") }); len(ds) != 0 {
		t.Fatalf("%v", ds)
	}
}
