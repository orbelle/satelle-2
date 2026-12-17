package tui

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

// AC5 (story sto_3074b2b2): satelle tui shows each agent as available,
// cooling until T with its cause, or in use as a backup for another agent
// with the items it serves, each on a line of its own, so at 80 columns
// (satelle status) every agent and its details stay visible.
func TestEachAgentsAvailabilityShows(t *testing.T) {
	f := fixture()
	f.Agents = []frame.Agent{
		{Agent: "claude", State: frame.AgentCooling, Until: "2026-12-17T10:00:00Z", Cause: "quota"},
		{Agent: "claude-api", State: frame.AgentBackup, InsteadOf: []string{"claude"}, Items: []string{"sto_a", "sto_b"}, Spend: "paid"},
		{Agent: "gemini", State: frame.AgentAvailable, Recovering: true},
		{Agent: "gemini-grok", State: frame.AgentAvailable},
		{Agent: "codex-backup", State: frame.AgentCooling, Until: "2026-12-17T11:30:00Z", Cause: "rate-limit"},
	}
	lines := Render(f, View{}, 80, 0)
	want := []string{
		"agents:",
		"  claude cooling until 2026-12-17T10:00:00Z (quota)",
		"  claude-api (paid) backup for claude on sto_a, sto_b",
		"  gemini available (recovering)",
		"  gemini-grok available",
		"  codex-backup cooling until 2026-12-17T11:30:00Z (rate-limit)",
	}
	if !strings.Contains(strings.Join(lines, "\n"), strings.Join(want, "\n")) {
		t.Fatalf("render:\n%s", strings.Join(lines, "\n"))
	}
}
