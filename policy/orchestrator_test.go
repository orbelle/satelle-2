package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const factoryAgents = `[agents.claude]
harness = "claude"
family = "anthropic"
model = "opus"
max_parallel = 3
launch = ["claude", "-p", "{prompt}", "--model", "opus", "--permission-mode", "auto", "--settings", "{settings}"]

[agents.gemini]
harness = "agy"
family = "google"
model = "gemini-4-neon-high"
launch = ["agy", "--model", "gemini-4-neon-high", "-p", "{prompt}"]
read_only = true

[agents.grok]
harness = "grok"
family = "google"
model = "gemini-4-neon-high"
launch = ["grok", "-m", "gemini-4-neon", "-p", "{prompt}"]
read_only = true

[launchers]
default = "headless"

[rosters]
objective-review = ["grok", "gemini"]
code-review = ["grok", "gemini"]
`

const factorySatelle = `name = "satelle-2-factory"
mode = "observe"

[members.self]
origin = "git@example.com:o/factory.git"

[members.satelle-2]
origin = "git@example.com:o/satelle-2.git"
`

func loadOrchestratorPolicy(t *testing.T, satelle string) *Policy {
	t.Helper()
	p, err := LoadFiles(map[string][]byte{"satelle.toml": []byte(satelle), "agents.toml": []byte(factoryAgents)}, "rev1")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAC1RequiredHarnessesAreEveryAgentsHarnessPlusTheOrchestrator(t *testing.T) {
	p := loadOrchestratorPolicy(t, factorySatelle)
	if got := p.RequiredHarnesses(); !slices.Equal(got, []string{"agy", "claude", "grok"}) {
		t.Fatalf("required set without [orchestrator] = %v, want agy, claude, grok", got)
	}
	p = loadOrchestratorPolicy(t, factorySatelle+"\n[orchestrator]\nharness = \"pi\"\n")
	if got := p.RequiredHarnesses(); !slices.Equal(got, []string{"agy", "claude", "grok", "pi"}) {
		t.Fatalf("required set with [orchestrator] harness = pi: %v", got)
	}
	if !p.Requires("pi") || p.Requires("cursor") {
		t.Fatalf("Requires disagrees with the set %v", p.RequiredHarnesses())
	}
}

func orchestratorErrors(t *testing.T, p *Policy) []kernel.Diagnostic {
	t.Helper()
	var out []kernel.Diagnostic
	for _, d := range p.Diagnose(nil).Errors() {
		if strings.HasPrefix(d.Location, "orchestrator.") {
			out = append(out, d)
		}
	}
	return out
}

func TestAC6ValidateNamesAnOrchestratorEntryOverTheProseBound(t *testing.T) {
	long := strings.Repeat("x", kernel.MaxProseByte)
	p := loadOrchestratorPolicy(t, factorySatelle+"\n[orchestrator]\nallow = [\"Run `make report` in the control checkout.\", \""+long+"\"]\nsoft_deny = [\"Never edit docs by hand.\"]\n")
	ds := orchestratorErrors(t, p)
	if len(ds) != 1 || ds[0].Location != "orchestrator.allow[1]" || !strings.Contains(ds[0].Message, "orchestrator.allow[1]") || !strings.Contains(ds[0].Message, "8192 bytes") {
		t.Fatalf("diagnostics: %v", ds)
	}
	ok := loadOrchestratorPolicy(t, factorySatelle+"\n[orchestrator]\nallow = [\"Run `make report` in the control checkout.\"]\n")
	if ds := orchestratorErrors(t, ok); len(ds) != 0 {
		t.Fatalf("a short entry is refused: %v", ds)
	}
}

func TestAC6ValidateRejectsAnUnregisteredOrchestratorHarnessListingTheRegisteredNames(t *testing.T) {
	p := loadOrchestratorPolicy(t, factorySatelle+"\n[orchestrator]\nharness = \"codex\"\n")
	ds := orchestratorErrors(t, p)
	if len(ds) != 1 || ds[0].Location != "orchestrator.harness" || !strings.Contains(ds[0].Message, `"codex"`) ||
		!strings.Contains(ds[0].Message, "claude, agy, grok, pi, cursor") {
		t.Fatalf("diagnostics: %v", ds)
	}
}

func TestAC6ValidateRejectsAnOrchestratorAllowEntryNamingANeverListCommand(t *testing.T) {
	p := loadOrchestratorPolicy(t, factorySatelle+"\n[orchestrator]\nallow = [\"Clean up with `git push --force origin x`.\"]\n")
	ds := orchestratorErrors(t, p)
	if len(ds) != 1 || ds[0].Location != "orchestrator.allow[0]" || !strings.Contains(ds[0].Message, "never-list") {
		t.Fatalf("diagnostics: %v", ds)
	}
}
