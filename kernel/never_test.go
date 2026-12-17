package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestAC7EveryNeverListRuleBelongsToExactlyOneEntry(t *testing.T) {
	entries := NeverEntries()
	if len(entries) != len(NeverProse) {
		t.Fatalf("%d entries for %d never-list lines", len(entries), len(NeverProse))
	}
	owner := map[string]int{}
	for i, e := range entries {
		if e.Prose != NeverProse[i] {
			t.Fatalf("entry %d is %q, want %q", i, e.Prose, NeverProse[i])
		}
		if len(e.Rules) == 0 && e.Gap == "" {
			t.Fatalf("entry %q has no rule and names no gap", e.Prose)
		}
		for _, r := range e.Rules {
			owner[r]++
		}
	}
	for _, r := range NeverDeny {
		if owner[r] != 1 {
			t.Fatalf("never-list rule %s belongs to %d entries", r, owner[r])
		}
	}
	gaps := map[string]bool{}
	for _, e := range (Harness{}).Unenforced() {
		gaps[e.Prose] = true
	}
	for _, want := range []string{"bypass branch protection", "production target", "secrets", "approve as a person"} {
		found := false
		for prose := range gaps {
			found = found || strings.Contains(prose, want)
		}
		if !found {
			t.Fatalf("no unenforced entry for %q: %v", want, gaps)
		}
	}
	if (Harness{Hooks: true}).Unenforced() != nil {
		t.Fatal("a harness with a pre-action hook leaves never-list entries unenforced")
	}
}

func TestAC1AgySyntaxRendersTheNeverListAsCommandAndReadFileRules(t *testing.T) {
	deny := AgySyntax.NeverDeny()
	for i, r := range deny {
		if !strings.HasPrefix(r, "command(") && !strings.HasPrefix(r, "read_file(") {
			t.Fatalf("agy deny %q is not a command(...) or read_file(...) rule", r)
		}
		if AgySyntax.claudeForm(r) != NeverDeny[i] {
			t.Fatalf("agy deny %q does not render %q", r, NeverDeny[i])
		}
	}
	for _, want := range []string{"command(git push --force*)", "command(gh pr merge --admin*)", "read_file(./.env)"} {
		if !slices.Contains(deny, want) {
			t.Fatalf("agy deny lacks %s: %q", want, deny)
		}
	}
	if !slices.Equal(ClaudeSyntax.NeverDeny(), NeverDeny) {
		t.Fatal("the grok and claude deny rules are not the kernel never-list's identical strings")
	}
}

func TestAC6AgyAndGrokAllowEntriesAreRefusedByNameWhenTheyMatchTheNeverList(t *testing.T) {
	p := Process{Repository: Repository{Orchestrator: Orchestrator{
		Agy:  HarnessRules{Allow: []string{"command(make report)", "command(git push --force origin x)", "unsandboxed(*)", "shell(ls)", "read_file(./.env)"}},
		Grok: HarnessRules{Allow: []string{"Bash(make report)", "Bash(gh pr merge --admin 3)", "Read(./.env.local)", "not a rule("}},
	}}}
	got := map[string]string{}
	for _, d := range p.OrchestratorDiagnostics() {
		got[d.Location] = d.Message
	}
	want := map[string]string{
		"orchestrator.agy.allow[1]":  "command(git push --force*)",
		"orchestrator.agy.allow[2]":  "unsandboxed(...)",
		"orchestrator.agy.allow[3]":  "names no agy action",
		"orchestrator.agy.allow[4]":  "read_file(./.env)",
		"orchestrator.grok.allow[1]": "Bash(gh pr merge --admin*)",
		"orchestrator.grok.allow[2]": "Read(./.env.*)",
		"orchestrator.grok.allow[3]": "is not a permission rule",
	}
	for loc, text := range want {
		if !strings.Contains(got[loc], text) {
			t.Fatalf("%s: %q, want it to name %q (all: %v)", loc, got[loc], text, got)
		}
	}
	for _, loc := range []string{"orchestrator.agy.allow[0]", "orchestrator.grok.allow[0]"} {
		if problem, refused := got[loc]; refused {
			t.Fatalf("%s refused: %s", loc, problem)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("diagnostics %v, want %v", got, want)
	}
}

func TestAC6GeneratedAllowRulesComeFirstThenTheHarnessEntriesInOrder(t *testing.T) {
	p := Process{Repository: Repository{Orchestrator: Orchestrator{Agy: HarnessRules{Allow: []string{"command(make a)", "command(make b)"}}, Grok: HarnessRules{Allow: []string{"Bash(make c)"}}}}}
	agy := p.OrchestratorAllowRules("agy")
	if !slices.Equal(agy[len(agy)-2:], []string{"command(make a)", "command(make b)"}) || agy[0] != "command(satelle status)" {
		t.Fatalf("agy allow: %q", agy)
	}
	grok := p.OrchestratorAllowRules("grok")
	if grok[len(grok)-1] != "Bash(make c)" || grok[0] != "Bash(satelle status)" || len(grok) != len(agy)-1 {
		t.Fatalf("grok allow: %q", grok)
	}
	for _, r := range append(agy, grok...) {
		if strings.HasPrefix(r, "command(") && AgySyntax.NeverMatch(r) != "" || strings.HasPrefix(r, "Bash(") && ClaudeSyntax.NeverMatch(r) != "" {
			t.Fatalf("generated allow %s matches the never-list", r)
		}
	}
}
