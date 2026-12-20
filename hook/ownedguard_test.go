package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func (r *repo) commitOwned(mode string) {
	r.t.Helper()
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), `name = "demo"
mode = "`+mode+`"
[members.self]
origin = ""
[members.self.commands]
test = "go test ./..."
[members.app]
origin = ""
[members.infra]
origin = ""
[[members.infra.owns]]
program = "flyctl"
env = ["FLY_API_TOKEN", "FLY_ACCESS_TOKEN"]
config = ["FLY_CONFIG_DIR"]
`)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "owned programs")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func withEnvFile(t *testing.T, env Env) (Env, string) {
	path := filepath.Join(t.TempDir(), "claude-env")
	env.Getenv = func(k string) string {
		if k == ClaudeEnvFileEnv {
			return path
		}
		return ""
	}
	return env, path
}

func TestAC2AnotherMembersSessionStartsWithTheDeclaredCredentialsUnsetAndAnEmptyConfigDirectory(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := withEnvFile(t, r.memberCheckout("app"))
	r.handle(env, "SessionStart", "app-session", nil)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "unset FLY_ACCESS_TOKEN FLY_API_TOKEN\n") {
		t.Fatalf("AC2: the session keeps the credentials:\n%s", text)
	}
	dir := filepath.Join(r.project, "runtime", "hook", "withheld", "app-session", "FLY_CONFIG_DIR")
	if !strings.Contains(text, "export FLY_CONFIG_DIR='"+dir+"'\n") {
		t.Fatalf("AC2: the config directory is not the session's own:\n%s", text)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("AC2: the config directory is not an empty directory: %v %v", entries, err)
	}
}

func TestAC3AnotherMembersSessionIsRefusedTheProgramInEnforceModeNamingItAndItsOwner(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env := r.memberCheckout("app")
	for _, command := range []string{"flyctl deploy", "sudo flyctl deploy", "env FLY_APP=x flyctl status", "exec flyctl logs", "command flyctl apps list", "/home/u/.fly/bin/flyctl deploy"} {
		reason := deny(t, r.handle(env, "PreToolUse", "app-session", bash(command)))
		for _, want := range []string{"rule owned-program", "flyctl is a program only member infra's sessions may run", "member app", "raise a story for member infra"} {
			if !strings.Contains(reason, want) {
				t.Errorf("AC3: the refusal of %q lacks %q: %s", command, want, reason)
			}
		}
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 6 {
		t.Fatalf("AC3: want 6 refused events, got %d", len(ev))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(ev[0].Evidence), &got); err != nil {
		t.Fatal(err)
	}
	if got["rule"] != "owned-program" || got["program"] != "flyctl" || got["owner"] != "infra" || got["member"] != "app" || got["mode"] != "enforce" {
		t.Fatalf("AC3: the refused event %s", ev[0].Evidence)
	}
	for _, command := range []string{"git commit -m 'flyctl deploy'", "grep -rn flyctl .", "command -v flyctl"} {
		if out := r.handle(env, "PreToolUse", "app-session", bash(command)); len(out) != 0 {
			t.Errorf("AC3: %q is refused: %s", command, out)
		}
	}
}

func TestAC3AnotherMembersSessionRecordsWouldRefuseInObserveMode(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("observe")
	if out := r.handle(r.memberCheckout("app"), "PreToolUse", "app-session", bash("sudo flyctl deploy")); len(out) != 0 {
		t.Fatalf("AC3: observe mode refused: %s", out)
	}
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"program":"flyctl"`) || !strings.Contains(ev[0].Evidence, `"owner":"infra"`) || !strings.Contains(ev[0].Evidence, `"mode":"observe"`) {
		t.Fatalf("AC3: the would_refuse events %+v", ev)
	}
}

func TestAC4TheOwningMembersSessionKeepsItsCredentialsAndRunsTheProgram(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := withEnvFile(t, r.memberCheckout("infra"))
	r.handle(env, "SessionStart", "infra-session", nil)
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "FLY_") {
		t.Fatalf("AC4: the owning member's session loses its credentials:\n%s", b)
	}
	if out := r.handle(env, "PreToolUse", "infra-session", bash("sudo flyctl deploy")); len(out) != 0 {
		t.Fatalf("AC4: the owning member's session is refused: %s", out)
	}
	if ev := r.events(factory.OpRefused); len(ev) != 0 {
		t.Fatalf("AC4: refused events %+v", ev)
	}
}

func TestAC5TheOrchestratorSessionHasNoDeclaredCredentialsAndIsRefusedTheProgram(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := withEnvFile(t, r.env)
	r.handle(env, "SessionStart", "orchestrator", nil)
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "unset FLY_ACCESS_TOKEN FLY_API_TOKEN\n") || !strings.Contains(string(b), "export FLY_CONFIG_DIR=") {
		t.Fatalf("AC5: the orchestrator keeps the credentials:\n%s", b)
	}
	reason := deny(t, r.handle(env, "PreToolUse", "orchestrator", bash("flyctl status")))
	if !strings.Contains(reason, "rule owned-program") || !strings.Contains(reason, "member infra") || !strings.Contains(reason, "bound to no member") {
		t.Fatalf("AC5: %s", reason)
	}
}
