package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func (r *repo) commitPublishWorkflow() {
	r.t.Helper()
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"),
		"name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@github.com:me/app.git\"\n[members.self.commands]\ntest = \"go test ./...\"\n")
	write(r.t, filepath.Join(r.root, ".satelle", "workflows", "publish.toml"), `name = "publish"
kind = "publish"
prefix = "pub"
version = 1
start = "regression"

[stations]
regression = { action = "run", actions = "regression.yml", next = "publish" }
publish = { action = "run", actions = "release.yml", next = "update" }
update = { action = "update", next = "done" }
done = { terminal = true }
`)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml", ".satelle/workflows/publish.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "publish workflow")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func bash(command string) map[string]any {
	return map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}}
}

func TestAC6AnAgentSessionsGhWorkflowRunOfRegressionOrReleaseAndSatelleUpdateAreRefusedNamingThePublishWorkflow(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitPublishWorkflow()
	for command, station := range map[string]string{
		"gh workflow run regression.yml --ref main -f commit=abc": "regression",
		"gh workflow run Release -f commit=abc":                   "publish",
		"\"$SATELLE_BIN\" update":                                 "update",
	} {
		reason := deny(t, r.run("PreToolUse", "orchestrator", bash(command)))
		for _, want := range []string{"rule publish-workflow", "workflow publish", "station " + station} {
			if !strings.Contains(reason, want) {
				t.Errorf("AC6: the refusal of %q lacks %q: %s", command, want, reason)
			}
		}
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 3 {
		t.Fatalf("AC6: want 3 refused events, got %d", len(ev))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(ev[0].Evidence), &got); err != nil {
		t.Fatal(err)
	}
	if got["rule"] != "publish-workflow" || got["workflow"] != "publish" || got["mode"] != "every" || got["tool"] != "Bash" {
		t.Fatalf("AC6: the refused event %s", ev[0].Evidence)
	}
	for _, command := range []string{"gh workflow run platforms.yml", "satelle update --check", "gh run watch 12"} {
		if out := r.run("PreToolUse", "orchestrator", bash(command)); len(out) != 0 {
			t.Errorf("AC6: %q is refused: %s", command, out)
		}
	}
}
