package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

// AC5 (story sto_3074b2b2): satelle status --json and tui list every agent
// the applied agents.toml declares with its availability: available, or
// cooling until T with its cause. The declaration's probe is read.
func TestStatusListsEachDeclaredAgentsAvailability(t *testing.T) {
	b := newBuildRepos(t, "")
	agents := `[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]

[agents.gemini]
harness = "agy"
family = "google"
launch = ["agy", "-p", "{prompt}"]
backup = ["claude"]
probe = ["agy", "-p", "Answer ok."]
`
	path := filepath.Join(b.control, ".satelle", "agents.toml")
	if err := os.WriteFile(path, []byte(agents), 0o644); err != nil {
		t.Fatal(err)
	}
	b.git(b.control, "add", ".satelle/agents.toml")
	b.git(b.control, "commit", "-q", "-m", "agents")
	b.rev = b.git(b.control, "rev-parse", "HEAD")
	if got := appliedAgents(b.state(), b.project())["gemini"].Probe; strings.Join(got, " ") != "agy -p Answer ok." {
		t.Fatalf("probe: %q", got)
	}
	host, _ := os.Hostname()
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	ev, _ := json.Marshal(factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Until: until, Scope: factory.ScopeFactory, Host: host})
	s := b.state()
	s.Events = []factory.Event{{Sequence: 1, Operation: factory.OpUnavailable, Evidence: string(ev)}}
	fr, err := monitorFrame(s, b.project(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Agents) != 2 || fr.Agents[0].Agent != "claude" || fr.Agents[0].State != frame.AgentAvailable ||
		fr.Agents[1].State != frame.AgentCooling || fr.Agents[1].Until != until || fr.Agents[1].Cause != "quota" {
		t.Fatalf("agents: %+v", fr.Agents)
	}
	if out := strings.Join(tui.Render(fr, tui.View{}, 80, 0), "\n"); !strings.Contains(out, "agents:\n  claude available\n  gemini cooling until "+until+" (quota)") {
		t.Fatalf("tui:\n%s", out)
	}
}
