package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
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
	Sandbox struct {
		Enabled                  bool `json:"enabled"`
		AllowUnsandboxedCommands bool `json:"allowUnsandboxedCommands"`
		Filesystem               struct {
			AllowWrite []string `json:"allowWrite"`
			DenyRead   []string `json:"denyRead"`
		} `json:"filesystem"`
	} `json:"sandbox"`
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

func writeBoth(t *testing.T, p *policy.Policy) (root string, orch, worker settingsFile) {
	t.Helper()
	root = testutil.TempDir(t)
	path, err := OrchestratorSettings(root, p)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, ".satelle", "runtime", "harness", p.Revision, "claude-orchestrator.json"); path != want {
		t.Fatalf("orchestrator file %s, want %s", path, want)
	}
	wpath, err := LaunchSettings(root, p, "")
	if err != nil {
		t.Fatal(err)
	}
	return root, readSettingsFile(t, path), readSettingsFile(t, wpath)
}

func TestAC4OrchestratorFileHoldsTheWorkerHooksAndAnAutoModeBlockForTheOrchestrator(t *testing.T) {
	p := orchestratorPolicy(t, "")
	root, orch, worker := writeBoth(t, p)
	if !reflect.DeepEqual(orch.Hooks, worker.Hooks) || len(orch.Hooks) != len(AppliedEvents) {
		t.Fatalf("orchestrator hooks differ from claude-settings.json's: %v vs %v", orch.Hooks, worker.Hooks)
	}
	for name, list := range map[string][]string{"environment": orch.AutoMode.Environment, "allow": orch.AutoMode.Allow, "soft_deny": orch.AutoMode.SoftDeny, "hard_deny": orch.AutoMode.HardDeny} {
		if len(list) < 2 || list[0] != "$defaults" {
			t.Fatalf("%s does not start with $defaults: %q", name, list)
		}
	}
	env := strings.Join(orch.AutoMode.Environment, "\n")
	for _, want := range []string{`Factory "press"`, "Control repository: the checkout at " + root + ", origin git@example.com:o/press.git",
		"Member engine: origin git@example.com:o/engine.git", "factory's orchestrator", "raises and routes work",
		"launches and supervises agent sessions and the driver", "never performs a station's work itself"} {
		if !strings.Contains(env, want) {
			t.Fatalf("environment lacks %q:\n%s", want, env)
		}
	}
	if state, _ := OrchestratorState(root, p); state != SettingsCurrent {
		t.Fatalf("state of a fresh file: %s", state)
	}
	changed := orchestratorPolicy(t, "[orchestrator]\nallow = [\"Run `make report`.\"]\n")
	if state, _ := OrchestratorState(root, changed); state != SettingsStale {
		t.Fatalf("state against another policy: %s", state)
	}
	if state, _ := OrchestratorState(testutil.TempDir(t), p); state != SettingsMissing {
		t.Fatalf("state with no file: %s", state)
	}
}

func TestAC5OrchestratorAllowNamesExactCommandsAndSoftDenyKeepsServeOutOfTerminals(t *testing.T) {
	_, orch, _ := writeBoth(t, orchestratorPolicy(t, ""))
	var cmds []string
	for _, e := range orch.AutoMode.Allow[1:] {
		got := kernel.ProseCommands(e)
		if len(got) == 0 {
			t.Fatalf("allow entry names no exact command: %q", e)
		}
		cmds = append(cmds, got...)
	}
	for _, want := range []string{"satelle status", "satelle show *", "satelle story list", "satelle story new *", "satelle sync",
		"satelle validate", "satelle park *", "satelle unpark *", "satelle service status", "satelle service restart",
		"satelle serve --drain", "hc run *", "hc read *", "hc wait *", "hc kill *", "hc rm *", "git switch -c *",
		"git push -u origin *", "gh pr create *", "gh pr merge *"} {
		if !slices.Contains(cmds, want) {
			t.Fatalf("allow lacks `%s`: %q", want, cmds)
		}
	}
	allow := strings.Join(orch.AutoMode.Allow, "\n")
	for _, want := range []string{"never anyone else's", "reviewer and worker sessions it launched", "never main",
		"git@example.com:o/press.git, git@example.com:o/engine.git"} {
		if !strings.Contains(allow, want) {
			t.Fatalf("allow lacks %q:\n%s", want, allow)
		}
	}
	soft := strings.Join(orch.AutoMode.SoftDeny, "\n")
	for _, want := range []string{"Never start `satelle serve` in a terminal", "Never kill or signal satelle serve's own processes"} {
		if !strings.Contains(soft, want) {
			t.Fatalf("soft_deny lacks %q:\n%s", want, soft)
		}
	}
}

func TestAC6OrchestratorEntriesFromSatelleTomlFollowTheGeneratedOnesInOrder(t *testing.T) {
	p := orchestratorPolicy(t, "[orchestrator]\nallow = [\"Run `make a`.\", \"Run `make b`.\"]\nsoft_deny = [\"Never touch c.\", \"Never touch d.\"]\n")
	_, orch, _ := writeBoth(t, p)
	base := orchestratorPolicy(t, "")
	_, plain, _ := writeBoth(t, base)
	if want := append(slices.Clone(plain.AutoMode.Allow), "Run `make a`.", "Run `make b`."); !slices.Equal(orch.AutoMode.Allow, want) {
		t.Fatalf("allow = %q, want %q", orch.AutoMode.Allow, want)
	}
	if want := append(slices.Clone(plain.AutoMode.SoftDeny), "Never touch c.", "Never touch d."); !slices.Equal(orch.AutoMode.SoftDeny, want) {
		t.Fatalf("soft_deny = %q, want %q", orch.AutoMode.SoftDeny, want)
	}
	over := orchestratorPolicy(t, "[orchestrator]\nallow = [\""+strings.Repeat("y", MaxProseByte)+"\"]\n")
	if _, err := OrchestratorSettings(testutil.TempDir(t), over); err == nil || !strings.Contains(err.Error(), "orchestrator.allow[0]") {
		t.Fatalf("an entry over the bound is written: %v", err)
	}
}

func TestAC11OrchestratorAndWorkerShareOneNeverList(t *testing.T) {
	_, orch, worker := writeBoth(t, orchestratorPolicy(t, ""))
	if !slices.Equal(orch.AutoMode.HardDeny, worker.AutoMode.HardDeny) {
		t.Fatalf("hard_deny differs:\n%q\n%q", orch.AutoMode.HardDeny, worker.AutoMode.HardDeny)
	}
	if !slices.Equal(orch.Permissions.Deny, worker.Permissions.Deny) || !slices.Equal(orch.Permissions.Deny[:len(kernel.NeverDeny)], kernel.NeverDeny) {
		t.Fatalf("permissions deny differs:\n%q\n%q", orch.Permissions.Deny, worker.Permissions.Deny)
	}
	for _, rule := range orch.Permissions.Deny[len(kernel.NeverDeny):] {
		if !strings.HasPrefix(rule, "Read(//") || !strings.Contains(rule, "/.satelle/runtime/") {
			t.Fatalf("beyond the never-list, permissions deny holds only the runtime's credentials: %q", rule)
		}
	}
	if !slices.Equal(orch.AutoMode.HardDeny, append([]string{"$defaults"}, kernel.NeverProse...)) {
		t.Fatalf("hard_deny is not the kernel's never-list: %q", orch.AutoMode.HardDeny)
	}
	hard := strings.Join(orch.AutoMode.HardDeny, "\n")
	for _, want := range []string{"force push", "push to main", "production target", "delete a remote", "secrets", "approve as a person"} {
		if !strings.Contains(hard, want) {
			t.Fatalf("hard_deny lacks %q", want)
		}
	}
	for _, e := range orch.AutoMode.Allow[1:] {
		for _, cmd := range kernel.ProseCommands(e) {
			for _, deny := range kernel.NeverDeny {
				if kernel.DenyMatches(deny, cmd) {
					t.Fatalf("orchestrator allow `%s` matches never-list rule %s", cmd, deny)
				}
			}
		}
	}
	if kernel.NeverListMatch("Use `git push --force origin x`.") == "" || kernel.NeverListMatch("Use `gh pr merge --admin 3`.") == "" {
		t.Fatal("the never-list check misses a forbidden command")
	}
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

func TestAC3OrchestratorSettingsConfineShellWritesToTheBoundaryAndDenyReadingTheRuntimeCredentials(t *testing.T) {
	p := orchestratorPolicy(t, "")
	root := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(root, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".satelle", "hub.local.toml"), []byte("hub = \"https://hub.example.net\"\ntoken_file = \"/secrets/hub.token\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := OrchestratorSettings(root, p)
	if err != nil {
		t.Fatal(err)
	}
	wpath, err := LaunchSettings(root, p, "")
	if err != nil {
		t.Fatal(err)
	}
	orch, worker := readSettingsFile(t, path), readSettingsFile(t, wpath)
	sb := orch.Sandbox
	if !reflect.DeepEqual(sb, worker.Sandbox) {
		t.Fatalf("orchestrator sandbox differs from the worker's:\n%+v\n%+v", sb, worker.Sandbox)
	}
	if !sb.Enabled || sb.AllowUnsandboxedCommands {
		t.Fatalf("orchestrator shell commands are not sandboxed: %+v", sb)
	}
	if !slices.Contains(sb.Filesystem.AllowWrite, "/"+physicalPath(root)) {
		t.Fatalf("allowWrite lacks the control checkout %s: %v", root, sb.Filesystem.AllowWrite)
	}
	for _, token := range []string{"/" + filepath.Join(physicalPath(root), ".satelle", "runtime", "hub.token"), "//secrets/hub.token"} {
		if !slices.Contains(sb.Filesystem.DenyRead, token) || !slices.Contains(orch.Permissions.Deny, "Read("+token+")") {
			t.Errorf("a shell or the Read tool may read %s: %v %v", token, sb.Filesystem.DenyRead, orch.Permissions.Deny)
		}
	}
	if c := Containment("claude", path); slices.Contains(c.Missing, "sandbox settings") {
		t.Fatalf("the orchestrator settings alone do not count as installed sandbox settings: %+v", c)
	}
}
