package integration

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

func TestValidatePolicyAtRevision(t *testing.T) {
	clearSatelleEnv(t)
	bin := testutil.Executable(testutil.TempDir(t), "satelle")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	repo := testutil.TempDir(t)
	sub := filepath.Join(repo, "src")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	validate := func(exit int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"validate"}, args...)...)
		cmd.Dir = sub
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("validate %v: expected exit %d: %v: %s", args, exit, err, out)
		}
		return string(out)
	}
	project := filepath.Join(repo, ".satelle")
	example, err := fs.Sub(policy.Packs, "packs/jidoka-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(project, example); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("add", ".satelle")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "policy")
	sha := git("rev-parse", "HEAD")
	p, _, err := policy.Validate(repo, "HEAD", nil)
	if err != nil || p.Revision != sha {
		t.Fatalf("policy not pinned to %s: %+v %v", sha, p, err)
	}
	plan := validate(0, "--plan")
	for _, want := range []string{"delivery/code", "permission-mode=acceptEdits", `scope.write=["**"]`, `scope.deny=[".satelle/**"`, `commands=["test" "vet"]`, `gates=["scope:observe"]`, "no-andon"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("missing %q: %s", want, plan)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("workflows/broken.toml", `name="broken"
kind="custom"
prefix="cus"
version=1
start="write"
[stations]
write={agent="claude",role="developer",worktree=true,gates=["approve"],return="write",next="lost"}`)
	got := validate(2)
	for _, want := range []string{"workflows/broken.toml", "rounds", "scope gate", "no-stop-at-source", "no-independent-check", "no-process-route", "no-andon", "consequence:", "repair:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	write("gates.toml", "invalid = [")
	if got := validate(2); !strings.Contains(got, "gates.toml:") {
		t.Fatal(got)
	}
	if got := validate(0, "--rev", "HEAD", "--plan"); got != plan {
		t.Fatalf("working tree affected committed policy: %s", got)
	}
	if err := os.Rename(project, filepath.Join(repo, "aside")); err != nil {
		t.Fatal(err)
	}
	if got := validate(0, "--plan", "--rev", sha); got != plan {
		t.Fatalf("missing worktree policy affected revision: %s", got)
	}
	validate(1, "--rev", "not-a-commit")
	validate(1, "--rev=--help")
	validate(1, "extra")
}
