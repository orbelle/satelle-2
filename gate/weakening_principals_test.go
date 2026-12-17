package gate

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1WeakeningsReportEveryChangeToThePrincipalsTable(t *testing.T) {
	applied := weakeningPolicy()
	applied.Principals = map[string]kernel.DeclaredPrincipal{
		"claude": {Kind: kernel.KindAgent, Roles: []string{"developer"}},
		"grok":   {Kind: kernel.KindAgent, Roles: []string{"reviewer"}},
	}
	if got := Weakenings(applied, clonePolicy(applied)); len(got) != 0 {
		t.Fatalf("an unchanged table reported: %+v", got)
	}
	candidate := clonePolicy(applied)
	candidate.Principals = map[string]kernel.DeclaredPrincipal{
		"claude": {Kind: kernel.KindAgent, Roles: []string{"developer", "reviewer"}},
		"gemini": {Kind: kernel.KindAgent, Roles: []string{"reviewer"}},
	}
	got := Weakenings(applied, candidate)
	want := []struct{ location, text string }{
		{".satelle/satelle.toml:principals.claude", "principal claude changed: agent with roles developer, reviewer, was agent with roles developer"},
		{".satelle/satelle.toml:principals.gemini", "principal gemini declared: agent with roles reviewer"},
		{".satelle/satelle.toml:principals.grok", "principal grok no longer declared"},
	}
	if len(got) != len(want) {
		t.Fatalf("findings: %+v", got)
	}
	for i, w := range want {
		if got[i].ID != PrincipalsChanged || got[i].Location != w.location || !strings.Contains(got[i].Text, w.text) {
			t.Errorf("finding %d: %+v, want %s %q", i, got[i], w.location, w.text)
		}
	}
}
