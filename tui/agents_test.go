package tui

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

// AC5 (story sto_3074b2b2): satelle tui shows each agent as available,
// cooling until T with its cause, or in use as a backup for another agent
// with the items it serves.
func TestEachAgentsAvailabilityShows(t *testing.T) {
	f := fixture()
	f.Agents = []frame.Agent{
		{Agent: "claude", State: frame.AgentCooling, Until: "2026-12-17T10:00:00Z", Cause: "quota"},
		{Agent: "claude-api", State: frame.AgentBackup, InsteadOf: []string{"claude"}, Items: []string{"sto_a", "sto_b"}, Spend: "paid"},
		{Agent: "gemini", State: frame.AgentAvailable, Recovering: true},
		{Agent: "gemini-grok", State: frame.AgentAvailable},
	}
	lines := Render(f, View{}, 200, 0)
	want := "agents: claude cooling until 2026-12-17T10:00:00Z (quota), claude-api (paid) backup for claude on sto_a, sto_b, gemini available (recovering), gemini-grok available"
	if !strings.Contains(strings.Join(lines, "\n"), want) {
		t.Fatalf("render:\n%s", strings.Join(lines, "\n"))
	}
}
