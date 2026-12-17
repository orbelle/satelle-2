package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC4PrincipalNameComesFromTheGitIdentity(t *testing.T) {
	for in, want := range map[string]string{
		"Ada Lovelace": "adalovelace", "  bob.mcallan ": "bob.mcallan", "Zoë Ann-Smith": "zoann-smith", "-._": "", "": "", "O'Brien_2": "obrien_2",
	} {
		if got := principalName(in); got != want {
			t.Errorf("principalName(%q) = %q, want %q", in, got, want)
		}
	}
}

func setupPolicy() *policy.Policy {
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{"claude": {Harness: "claude"}, "opus": {Harness: "claude"}, "gemini": {Harness: "agy"}}
	p.Principals = map[string]kernel.DeclaredPrincipal{"claude": {Kind: kernel.KindAgent, Roles: []string{"developer"}}}
	return p
}

func TestAC4SetupRecordsTheAgentSessionThatRanIt(t *testing.T) {
	t.Setenv(principalEnv, "")
	t.Setenv("SATELLE_AGENT", "")
	t.Setenv("CLAUDECODE", "")
	if name, kind := setupRunner(setupPolicy(), "ada"); name != "ada" || kind != kernel.KindPerson {
		t.Errorf("a person's shell: %s %s", name, kind)
	}
	if name, kind := setupRunner(setupPolicy(), ""); name != "" || kind != "" {
		t.Errorf("no fallback: %s %s", name, kind)
	}
	t.Setenv("CLAUDECODE", "1")
	if name, kind := setupRunner(setupPolicy(), "ada"); name != "claude" || kind != kernel.KindAgent {
		t.Errorf("a claude session with claude declared: %s %s", name, kind)
	}
	undeclared := setupPolicy()
	undeclared.Principals = nil
	if name, kind := setupRunner(undeclared, "ada"); name != "a claude session" || kind != kernel.KindAgent {
		t.Errorf("a claude session with two claude agents: %s %s", name, kind)
	}
	t.Setenv("SATELLE_AGENT", "gemini")
	if name, kind := setupRunner(setupPolicy(), "ada"); name != "gemini" || kind != kernel.KindAgent {
		t.Errorf("a driver session: %s %s", name, kind)
	}
	t.Setenv(principalEnv, "orchestrator-claude")
	if name, kind := setupRunner(setupPolicy(), "ada"); name != "orchestrator-claude" || kind != kernel.KindAgent {
		t.Errorf("a session declaring its principal: %s %s", name, kind)
	}
}

func TestAC4NoAgentPrincipalReceivesOwner(t *testing.T) {
	repo := testutil.TempDir(t)
	gitIn := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	gitIn("init", "-q")
	gitIn("config", "user.name", "Ada Lovelace")
	owner, source, err := hostOwner(repo, setupPolicy(), "claude", kernel.KindAgent)
	if err != nil || owner.Name != "adalovelace" || !strings.Contains(source, `git identity "Ada Lovelace"`) || owner.OSUser == "" {
		t.Fatalf("owner from the git identity: %+v %q %v", owner, source, err)
	}
	gitIn("config", "user.name", "Claude")
	if _, _, err := hostOwner(repo, setupPolicy(), "a claude session", kernel.KindAgent); err == nil || !strings.Contains(err.Error(), "an agent never receives owner") {
		t.Fatalf("a git identity naming an agent principal: %v", err)
	}
	gitIn("config", "user.name", "Opus")
	if _, _, err := hostOwner(repo, setupPolicy(), "opus", kernel.KindAgent); err == nil {
		t.Fatal("the agent running setup became owner")
	}
}
