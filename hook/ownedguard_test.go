package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/worktree"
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
[members.app.commands]
test = "go test ./..."
[members.infra]
origin = ""
[members.infra.commands]
test = "go test ./..."
[[members.infra.owns]]
program = "flyctl"
env = ["FLY_API_TOKEN", "FLY_ACCESS_TOKEN"]
config = ["FLY_CONFIG_DIR"]
`)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "--allow-empty", "-m", "owned programs")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func (r *repo) memberStory(member string) worktree.Lease {
	r.t.Helper()
	f := r.ledger()
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return r.policyAt().Process, r.rev, nil
	}); err != nil && !strings.Contains(err.Error(), "already") {
		r.t.Fatal(err)
	}
	st, err := f.NewStory("bob", factory.StoryFile{Title: "owned " + member, Member: member, Workflow: "delivery"})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", st.ID); err != nil {
		r.t.Fatal(err)
	}
	it, err := f.Claim("bob", factory.Claim{Item: st.ID, Interactive: true})
	if err != nil {
		r.t.Fatal(err)
	}
	w, err := gitx.EnsureWorktree(r.root, filepath.Join(filepath.Dir(r.root), filepath.Base(r.root)+"-wt"), it.ID, "main", "")
	if err != nil {
		r.t.Fatal(err)
	}
	if err := f.RecordWorktree("bob", it.ID, it.Lease.Epoch, w.Branch, w.Base); err != nil {
		r.t.Fatal(err)
	}
	l := worktree.Lease{Item: it.ID, Epoch: it.Lease.Epoch, Until: it.Lease.Until, Holder: "bob", Member: member, Station: it.Station,
		Base: w.Base, Policy: r.rev, Branch: w.Branch, Worktree: w.Path, Checkout: r.root, Project: r.project}
	if err := worktree.Write(filepath.Join(r.project, "runtime"), l); err != nil {
		r.t.Fatal(err)
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: r.project, Item: it.ID}); err != nil {
		r.t.Fatal(err)
	}
	return l
}

func policyMode(r *repo) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.root, ".satelle", "satelle.toml"))
	if err != nil {
		r.t.Fatal(err)
	}
	if strings.Contains(string(b), `mode = "enforce"`) {
		return "enforce"
	}
	return "observe"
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

func (r *repo) storySession(member string, envFile bool) (Env, string) {
	r.t.Helper()
	mode := policyMode(r)
	r.commitOwned("observe")
	l := r.memberStory(member)
	r.commitOwned(mode)
	env := r.env
	env.Root, env.Control = l.Worktree, r.root
	path := ""
	if envFile {
		env, path = withEnvFile(r.t, env)
	}
	return env, path
}

func (r *repo) handleIn(env Env, event, session string, extra map[string]any) []byte {
	r.t.Helper()
	m := map[string]any{"session_id": session, "cwd": env.Root, "hook_event_name": event}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	out, err := Handle(env, event, b)
	if err != nil {
		r.t.Fatalf("%s: %v", event, err)
	}
	return out
}

func TestAC2AnotherMembersSessionStartsWithTheDeclaredCredentialsUnsetAndAnEmptyConfigDirectory(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := r.storySession("app", true)
	r.handleIn(env, "SessionStart", "app-session", nil)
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

func TestAC2ASessionWithoutAClaudeEnvFileRecordsAGapNamingTheCredentialsItKeeps(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, _ := r.storySession("app", false)
	r.handleIn(env, "SessionStart", "app-session", nil)
	ev := r.events(factory.OpHookGap)
	if !slices.ContainsFunc(ev, func(e factory.Event) bool {
		return strings.Contains(e.Evidence, ClaudeEnvFileEnv+" is not set") && strings.Contains(e.Evidence, "FLY_API_TOKEN") && strings.Contains(e.Evidence, "FLY_CONFIG_DIR")
	}) {
		t.Fatalf("AC2: no hook gap records the credentials the session keeps: %+v", ev)
	}
}

func TestAC3AnotherMembersSessionIsRefusedTheProgramInEnforceModeNamingItAndItsOwner(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, _ := r.storySession("app", false)
	r.handleIn(env, "SessionStart", "app-session", nil)
	for _, command := range []string{"flyctl deploy", "sudo flyctl deploy", "env FLY_APP=x flyctl status", "exec flyctl logs", "command flyctl apps list", "/home/u/.fly/bin/flyctl deploy", `x="$(flyctl apps list)"`} {
		reason := deny(t, r.handleIn(env, "PreToolUse", "app-session", bash(command)))
		for _, want := range []string{"rule owned-program", "flyctl is a program only member infra's sessions may run", "member app", "raise a story for member infra"} {
			if !strings.Contains(reason, want) {
				t.Errorf("AC3: the refusal of %q lacks %q: %s", command, want, reason)
			}
		}
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 7 {
		t.Fatalf("AC3: want 7 refused events, got %d", len(ev))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(ev[0].Evidence), &got); err != nil {
		t.Fatal(err)
	}
	if got["rule"] != "owned-program" || got["program"] != "flyctl" || got["owner"] != "infra" || got["member"] != "app" || got["mode"] != "enforce" {
		t.Fatalf("AC3: the refused event %s", ev[0].Evidence)
	}
	for _, command := range []string{"git commit -m 'flyctl deploy'", "grep -rn flyctl .", "command -v flyctl"} {
		if out := r.handleIn(env, "PreToolUse", "app-session", bash(command)); len(out) != 0 {
			t.Errorf("AC3: %q is refused: %s", command, out)
		}
	}
}

func TestAC3AnotherMembersSessionRecordsWouldRefuseInObserveMode(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("observe")
	env, _ := r.storySession("app", false)
	r.handleIn(env, "SessionStart", "app-session", nil)
	if out := r.handleIn(env, "PreToolUse", "app-session", bash("sudo flyctl deploy")); len(out) != 0 {
		t.Fatalf("AC3: observe mode refused: %s", out)
	}
	ev := r.events(factory.OpWouldRefuse)
	if !slices.ContainsFunc(ev, func(e factory.Event) bool {
		return strings.Contains(e.Evidence, `"program":"flyctl"`) && strings.Contains(e.Evidence, `"owner":"infra"`) && strings.Contains(e.Evidence, `"mode":"observe"`)
	}) {
		t.Fatalf("AC3: the would_refuse events %+v", ev)
	}
}

func TestAC4TheOwningMembersSessionKeepsItsCredentialsAndRunsTheProgram(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := r.storySession("infra", true)
	r.handleIn(env, "SessionStart", "infra-session", nil)
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "FLY_") {
		t.Fatalf("AC4: the owning member's session loses its credentials:\n%s", b)
	}
	if out := r.handleIn(env, "PreToolUse", "infra-session", bash("sudo flyctl deploy")); len(out) != 0 {
		t.Fatalf("AC4: the owning member's session is refused: %s", out)
	}
	if ev := r.events(factory.OpRefused); len(ev) != 0 {
		t.Fatalf("AC4: refused events %+v", ev)
	}
}

func TestAC4ASessionNotBoundToTheOwningMembersLiveLeaseIsWithheldAndRefused(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	env, path := withEnvFile(t, r.memberCheckout("infra"))
	r.handle(env, "SessionStart", "infra-checkout", nil)
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "unset FLY_ACCESS_TOKEN FLY_API_TOKEN\n") {
		t.Fatalf("AC4: an unbound session in the owning member's checkout keeps the credentials:\n%s", b)
	}
	deny(t, r.handle(env, "PreToolUse", "infra-checkout", bash("flyctl deploy")))
	story, _ := r.storySession("infra", false)
	r.handleIn(story, "SessionStart", "bound-session", nil)
	reason := deny(t, r.handleIn(story, "PreToolUse", "intruder", bash("flyctl deploy")))
	if !strings.Contains(reason, "bound to no member") {
		t.Fatalf("AC4: a session not bound to the lease ran as the owner: %s", reason)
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
