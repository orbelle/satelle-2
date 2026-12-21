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
	Settings      []string
	Orchestrator  OrchestratorMechanism
	Headless      HeadlessMechanism
}

type HeadlessMechanism struct {
	Flags          []string
	PermissionFlag string
	DefaultMode    string
	RunMode        string
	CommandModes   []string
	BypassFlags    []string
	Repair         string
}

type OrchestratorMechanism struct {
	File    string
	Args    []string
	Syntax  RuleSyntax
	Pending string
}

func (h Harness) Built() bool { return h.Orchestrator.Pending == "" }

const (
	HarnessStoryPiCursor   = "harness-04-orchestrator-pi-cursor.md"
	ClaudeOrchestratorFile = "claude-orchestrator.json"
	AgyOrchestratorFile    = "agy-orchestrator.json"
	GrokOrchestratorFile   = "grok-orchestrator.json"
)

var Harnesses = []Harness{
	{Name: "claude", Program: "claude", IdentityFlag: "--version", Identity: regexp.MustCompile(`\(Claude Code\)`),
		Install: "curl -fsSL https://claude.ai/install.sh | bash (https://docs.anthropic.com/en/docs/claude-code/setup)",
		SignIn:  "claude auth login", Hooks: true, Settings: []string{".claude/settings.json", ".claude/settings.local.json"},
		Orchestrator: OrchestratorMechanism{File: ClaudeOrchestratorFile, Syntax: ClaudeSyntax, Args: []string{"--settings", "{settings}", "--permission-mode", "auto"}},
		Headless: HeadlessMechanism{Flags: []string{"-p", "--print"}, PermissionFlag: "--permission-mode", DefaultMode: "default", RunMode: "auto",
			CommandModes: []string{"auto", "bypassPermissions"}, BypassFlags: []string{"--dangerously-skip-permissions"},
			Repair: "use --permission-mode auto with --output-format stream-json --verbose"}},
	{Name: "agy", Program: "agy", IdentityFlag: "--help", Identity: regexp.MustCompile(`^Usage of agy:`),
		Install: "curl -fsSL https://antigravity.google/cli/install.sh | bash (https://antigravity.google/docs/cli/install)",
		SignIn:  "agy login", Orchestrator: OrchestratorMechanism{File: AgyOrchestratorFile, Syntax: AgySyntax,
			Args: []string{"--settings", "{settings}", "--mode", "auto", "--prompt-interactive", "{context}"}}},
	{Name: "grok", Program: "grok", IdentityFlag: "--version", Identity: regexp.MustCompile(`^grok \d`),
		Install: "curl -fsSL https://x.ai/cli/install.sh | bash (https://docs.x.ai/build/overview)",
		SignIn:  "grok login", Orchestrator: OrchestratorMechanism{File: GrokOrchestratorFile, Syntax: ClaudeSyntax,
			Args: []string{"--permission-mode", "auto", "{rules}"}}},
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
	Harness    string            `toml:"harness" json:",omitempty"`
	Principal  string            `toml:"principal" json:",omitempty"`
	Role       string            `toml:"role" json:",omitempty"`
	Allow      []string          `toml:"allow" json:",omitempty"`
	SoftDeny   []string          `toml:"soft_deny" json:",omitempty"`
	LeastRoles map[string]string `toml:"least_roles" json:",omitempty"`
	Agy        HarnessRules      `toml:"agy" json:",omitzero"`
	Grok       HarnessRules      `toml:"grok" json:",omitzero"`
}

type HarnessRules struct {
	Allow []string `toml:"allow" json:",omitempty"`
}

func (o Orchestrator) RulesFor(harness string) HarnessRules {
	switch harness {
	case "agy":
		return o.Agy
	case "grok":
		return o.Grok
	}
	return HarnessRules{}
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
