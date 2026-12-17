package kernel

import (
	"maps"
	"regexp"
	"slices"
)

type Harness struct {
	Name, Program string
	IdentityFlag  string
	Identity      *regexp.Regexp
	Install       string
	SignIn        string
	Hooks         bool
	Orchestrator  OrchestratorMechanism
}

type OrchestratorMechanism struct {
	File    string
	Args    []string
	Pending string
}

func (h Harness) Built() bool { return h.Orchestrator.Pending == "" }

const (
	HarnessStoryAgyGrok    = "harness-03-orchestrator-agy-grok.md"
	HarnessStoryPiCursor   = "harness-04-orchestrator-pi-cursor.md"
	ClaudeOrchestratorFile = "claude-orchestrator.json"
)

var Harnesses = []Harness{
	{Name: "claude", Program: "claude", IdentityFlag: "--version", Identity: regexp.MustCompile(`\(Claude Code\)`),
		Install: "curl -fsSL https://claude.ai/install.sh | bash (https://docs.anthropic.com/en/docs/claude-code/setup)",
		SignIn:  "claude auth login", Hooks: true,
		Orchestrator: OrchestratorMechanism{File: ClaudeOrchestratorFile, Args: []string{"--settings", "{settings}", "--permission-mode", "auto"}}},
	{Name: "agy", Program: "agy", IdentityFlag: "--help", Identity: regexp.MustCompile(`^Usage of agy:`),
		Install: "curl -fsSL https://antigravity.google/cli/install.sh | bash (https://antigravity.google/docs/cli/install)",
		SignIn:  "agy login", Orchestrator: OrchestratorMechanism{Pending: HarnessStoryAgyGrok}},
	{Name: "grok", Program: "grok", IdentityFlag: "--version", Identity: regexp.MustCompile(`^grok \d`),
		Install: "curl -fsSL https://x.ai/cli/install.sh | bash (https://docs.x.ai/build/overview)",
		SignIn:  "grok login", Orchestrator: OrchestratorMechanism{Pending: HarnessStoryAgyGrok}},
	{Name: "pi", Program: "pi", IdentityFlag: "--help", Identity: regexp.MustCompile(`^pi - AI coding assistant`),
		Install: "npm install -g @mariozechner/pi-coding-agent",
		SignIn:  "pi auth login PROVIDER", Orchestrator: OrchestratorMechanism{Pending: HarnessStoryPiCursor}},
	{Name: "cursor", Program: "cursor-agent", IdentityFlag: "--help", Identity: regexp.MustCompile(`(?i)cursor`),
		Install: "curl https://cursor.com/install -fsS | bash (https://cursor.com/cli)",
		SignIn:  "cursor-agent login", Orchestrator: OrchestratorMechanism{Pending: HarnessStoryPiCursor}},
}

func LookupHarness(name string) (Harness, bool) {
	i := slices.IndexFunc(Harnesses, func(h Harness) bool { return h.Name == name })
	if i < 0 {
		return Harness{}, false
	}
	return Harnesses[i], true
}

func HarnessNames() []string {
	out := make([]string, len(Harnesses))
	for i, h := range Harnesses {
		out[i] = h.Name
	}
	return out
}

type Orchestrator struct {
	Harness  string   `toml:"harness" json:",omitempty"`
	Allow    []string `toml:"allow" json:",omitempty"`
	SoftDeny []string `toml:"soft_deny" json:",omitempty"`
}

func (p Process) RequiredHarnesses() []string {
	set := map[string]bool{}
	for _, a := range p.Agents {
		if a.Harness != "" {
			set[a.Harness] = true
		}
	}
	if p.Orchestrator.Harness != "" {
		set[p.Orchestrator.Harness] = true
	}
	return slices.Sorted(maps.Keys(set))
}

func (p Process) Requires(harness string) bool {
	return slices.Contains(p.RequiredHarnesses(), harness)
}

func (p Process) HarnessProgram(harness string) string {
	for _, name := range names(p.Agents) {
		if a := p.Agents[name]; a.Harness == harness && len(a.Launch) > 0 && a.Launch[0] != "" {
			return a.Launch[0]
		}
	}
	if h, ok := LookupHarness(harness); ok {
		return h.Program
	}
	return harness
}
