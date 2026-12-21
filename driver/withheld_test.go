package driver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const showCredentials = `printf '%s|%s|' "${FLY_API_TOKEN-unset}" "$FLY_CONFIG_DIR"; ls -A "$FLY_CONFIG_DIR" | wc -l`

func ownedPolicy() kernel.Process {
	return kernel.Process{Repository: kernel.Repository{Members: map[string]kernel.Member{
		"satelle-2-infra": {Owns: []kernel.Owned{{Program: "flyctl", Env: []string{"FLY_API_TOKEN"}, Config: []string{"FLY_CONFIG_DIR"}}}},
		"satelle-2":       {},
	}}}
}

func withheldSession(t *testing.T, member string) (string, []string) {
	t.Helper()
	t.Setenv("FLY_API_TOKEN", "secret")
	t.Setenv("FLY_CONFIG_DIR", filepath.Join(t.TempDir(), "fly"))
	sessionDir := t.TempDir()
	w := ownedPolicy().Withheld(member)
	if err := prepareWithheld(w, sessionDir); err != nil {
		t.Fatal(err)
	}
	return sessionDir, withheldEnv(w, sessionDir)
}

func TestAC2AHeadlessSessionOfAnotherMemberStartsWithoutTheCredentialsAndAnEmptyConfigDirectory(t *testing.T) {
	sessionDir, env := withheldSession(t, "satelle-2")
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	p, how, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "{ " + showCredentials + "; } > " + out}}, dir, env, os.Stderr, noRegister)
	if err != nil || how != started {
		t.Fatal(err)
	}
	select {
	case <-p.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end")
	}
	b, _ := os.ReadFile(out)
	want := "unset|" + filepath.Join(sessionDir, WithheldDir, "FLY_CONFIG_DIR") + "|0\n"
	if strings.ReplaceAll(string(b), " ", "") != want {
		t.Fatalf("AC2: the session saw %q, want %q", b, want)
	}
}

func TestAC2ALauncherWrappedSessionOfAnotherMemberStartsWithoutTheCredentials(t *testing.T) {
	sessionDir, env := withheldSession(t, "satelle-2")
	plan := Resolve(kernel.Launcher{Name: "tmux", Start: []string{"{launch}"}}, kernel.Agent{Launch: []string{"sh", "-c", showCredentials}}, Vars{}, env)
	if plan.Start[0] != "env" || plan.Start[1] != "-u" || plan.Start[2] != "FLY_API_TOKEN" {
		t.Fatalf("AC2: the wrapped launch does not unset the credential: %q", plan.Start)
	}
	b, err := exec.Command(plan.Start[0], plan.Start[1:]...).Output()
	want := "unset|" + filepath.Join(sessionDir, WithheldDir, "FLY_CONFIG_DIR") + "|0"
	if err != nil || strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "") != want {
		t.Fatalf("AC2: the wrapped session saw %q (%v), want %q", b, err, want)
	}
}

func TestAC4TheOwningMembersSessionKeepsItsCredentials(t *testing.T) {
	_, env := withheldSession(t, "satelle-2-infra")
	if len(env) != 0 {
		t.Fatalf("AC4: the owning member's session is withheld %q", env)
	}
	got := ApplyEnv(os.Environ(), env)
	if !strings.Contains(strings.Join(got, "\n"), "FLY_API_TOKEN=secret") {
		t.Fatal("AC4: the owning member's session lost its token")
	}
}

func showWithheld(t *testing.T, env []string) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	p, how, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "{ " + showCredentials + "; } > " + out}}, dir, env, os.Stderr, noRegister)
	if err != nil || how != started {
		t.Fatal(err)
	}
	select {
	case <-p.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end")
	}
	b, _ := os.ReadFile(out)
	return strings.ReplaceAll(string(b), " ", "")
}

func TestAC2ARecoverySessionOfAnotherMemberStartsWithoutTheCredentialsAndAnEmptyConfigDirectory(t *testing.T) {
	t.Setenv("FLY_API_TOKEN", "secret")
	t.Setenv("FLY_CONFIG_DIR", filepath.Join(t.TempDir(), "fly"))
	sessionDir := filepath.Join(t.TempDir(), "sto_1-recovery-1")
	r := &Recovery{Item: "sto_1"}
	env, err := r.sessionEnv(&policy.Policy{Process: ownedPolicy()}, &factory.Item{ID: "sto_1", Member: "satelle-2"}, "claude", "sto_1-recovery-1", sessionDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := showWithheld(t, env), "unset|"+filepath.Join(sessionDir, WithheldDir, "FLY_CONFIG_DIR")+"|0\n"; got != want {
		t.Fatalf("AC2: the recovery session saw %q, want %q", got, want)
	}
	env, err = r.sessionEnv(&policy.Policy{Process: ownedPolicy()}, &factory.Item{ID: "sto_1", Member: "satelle-2-infra"}, "claude", "sto_1-recovery-1", sessionDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := showWithheld(t, env); !strings.HasPrefix(got, "secret|") {
		t.Fatalf("AC4: the owning member's recovery session saw %q", got)
	}
}
