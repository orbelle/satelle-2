package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

const orchestratorSatelle = `name = "press"
[members.self]
origin = "git@example.com:o/press.git"
[members.self.commands]
test = "go test ./..."
[members.engine]
origin = "git@example.com:o/engine.git"
`

const orchestratorAgents = `[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]
`

const orchestratorWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"
[stations.code]
role = "developer"
agent = "claude"
worktree = true
commands = ["test"]
next = "done"
[stations.done]
terminal = true
`

type settingsFile struct {
	AutoMode    AutoMode                   `json:"autoMode"`
	Hooks       map[string]json.RawMessage `json:"hooks"`
	Permissions struct {
		Deny []string `json:"deny"`
	} `json:"permissions"`
	Sandbox json.RawMessage `json:"sandbox"`
}

func orchestratorPolicy(t *testing.T, extra string) *policy.Policy {
	t.Helper()
	p, err := policy.LoadFiles(map[string][]byte{
		"satelle.toml":            []byte(orchestratorSatelle + extra),
		"agents.toml":             []byte(orchestratorAgents),
		"workflows/delivery.toml": []byte(orchestratorWorkflow),
	}, "0123456789abcdef0123")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readSettingsFile(t *testing.T, path string) settingsFile {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s settingsFile
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAC10OrchestratorSessionStartContextNamesTheRoleHarnessAndRevision(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	text := context(t, r.run("SessionStart", "orch", map[string]any{"source": "startup"}), "SessionStart")
	for _, want := range []string{"This session is the factory's orchestrator", "harness claude", "applied revision " + r.rev[:12],
		"never performs a station's work itself"} {
		if !strings.Contains(text, want) {
			t.Fatalf("SessionStart context lacks %q:\n%s", want, text)
		}
	}
	r.env.Orchestrator = OrchestratorSession{}
	if text := context(t, r.run("SessionStart", "worker", map[string]any{"source": "startup"}), "SessionStart"); strings.Contains(text, "orchestrator") {
		t.Fatalf("a session not started as the orchestrator is told it is:\n%s", text)
	}
}

func TestAC1OrchestratorAndWorkerLaunchSettingsHoldNoSandboxAndDenyReadingTheRuntimeCredentials(t *testing.T) {
	p := orchestratorPolicy(t, "")
	root := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(root, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".satelle", "hub.local.toml"), []byte("hub = \"https://hub.example.net\"\ntoken_file = \"/secrets/hub.token\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wpath, err := LaunchSettings(root, p, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{wpath} {
		s := readSettingsFile(t, f)
		if s.Sandbox != nil {
			t.Fatalf("%s holds a sandbox key: %s", f, s.Sandbox)
		}
		for _, token := range []string{"/" + filepath.Join(physicalPath(root), ".satelle", "runtime", "hub.token"), "//secrets/hub.token"} {
			if !slices.Contains(s.Permissions.Deny, "Read("+token+")") {
				t.Errorf("%s: the Read tool may read %s: %v", f, token, s.Permissions.Deny)
			}
		}
	}
}
