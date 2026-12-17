package kernel

import (
	"slices"
	"strings"
	"testing"
)

func principalsProcess(principals map[string]DeclaredPrincipal) Process {
	var p Process
	p.Name = "fac"
	p.Workflows = map[string]Flow{"delivery": {Stations: map[string]Station{"code": {Role: "developer"}, "review": {Gates: []string{"approve"}}}}}
	p.Gates = map[string]Gate{"approve": {Kind: "approval", Role: "reviewer"}}
	p.Principals = principals
	return p
}

func principalDiagnostics(p Process) map[string]string {
	out := map[string]string{}
	for _, d := range p.Diagnose(nil) {
		if strings.HasPrefix(d.Location, "principals.") {
			if d.File != repoFile || d.Severity != SeverityError {
				panic(d.Location)
			}
			out[d.Location] = d.Message
		}
	}
	return out
}

func TestAC1PrincipalsTableChecksRolesKindsAndOwner(t *testing.T) {
	good := principalsProcess(map[string]DeclaredPrincipal{
		"claude": {Kind: KindAgent, Roles: []string{"developer"}},
		"gemini": {Kind: KindAgent, Roles: []string{"reviewer", "probe"}},
		"ada":    {Kind: KindPerson, Roles: []string{"reviewer"}, OSUser: "ada"},
	})
	if got := principalDiagnostics(good); len(got) != 0 {
		t.Fatalf("a valid table: %v", got)
	}
	bad := principalsProcess(map[string]DeclaredPrincipal{
		"claude":    {Kind: KindAgent, Roles: []string{"developer", "owner"}},
		"grok":      {Kind: KindAgent, Roles: []string{"planner"}},
		"robot":     {Kind: "bot", Roles: []string{"developer"}},
		"idle":      {Kind: KindAgent},
		"ada":       {Kind: KindPerson, Roles: []string{"owner"}},
		"mapped":    {Kind: KindAgent, Roles: []string{"developer"}, OSUser: "bob"},
		"agent:bad": {Kind: KindAgent, Roles: []string{"developer"}},
	})
	got := principalDiagnostics(bad)
	want := map[string]string{
		"principals.claude.roles[1]": `agent principal "claude" holds role owner`,
		"principals.grok.roles[0]":   `unknown role "planner"`,
		"principals.robot.kind":      `unknown kind "bot"`,
		"principals.idle.roles":      "no roles",
		"principals.ada.roles[0]":    `principal "ada" holds role owner`,
		"principals.mapped.os_user":  "an agent principal maps no OS user",
		"principals.agent:bad":       `principal name "agent:bad" is not a plain name`,
	}
	for loc, msg := range want {
		if got[loc] != msg {
			t.Errorf("%s: %q, want %q", loc, got[loc], msg)
		}
	}
	if len(got) != len(want) {
		t.Errorf("diagnostics: %v", got)
	}
}

func TestAC1KnownRolesAreTheBuiltinsAndWhatThePolicyRequires(t *testing.T) {
	p := principalsProcess(nil)
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"budget": {Mode: "decision", Role: "treasurer", Version: 1}}
	want := []string{"developer", "driver", "intake", "operator", "orchestrator", "owner", "probe", "reviewer", "treasurer"}
	if got := p.Roles(); !slices.Equal(got, want) {
		t.Fatalf("roles: %v, want %v", got, want)
	}
}
