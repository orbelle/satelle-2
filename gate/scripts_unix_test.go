//go:build linux || darwin

package gate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func fixtureRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := testutil.TempDir(t)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-q", "-m", "fixture")
	return dir, run("rev-parse", "HEAD")
}

// AC5: a check command naming {scripts} or SATELLE_SCRIPTS runs the applied
// policy revision's scripts from the control repository's objects, on a
// detached checkout of a member that has no .satelle/; the working tree's
// copy never runs and the private directory is removed afterwards.
func TestCheckCommandRunsTheAppliedScripts(t *testing.T) {
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	control, policyRev := fixtureRepo(t, map[string]string{".satelle/scripts/check.sh": "#!/bin/sh\necho applied check in $(basename \"$(pwd)\") $([ -d .satelle ] && echo with || echo without) .satelle\n"})
	if err := os.WriteFile(filepath.Join(control, ".satelle/scripts/check.sh"), []byte("echo working tree\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	member, rev := fixtureRepo(t, map[string]string{"main.go": "package main\n"})
	for _, command := range []string{"sh {scripts}/check.sh", "sh \"$SATELLE_SCRIPTS/check.sh\""} {
		c := check{name: "unit", command: command, timeout: time.Minute}
		r := factory.CheckResult{Gate: "unit", Result: "pass", Policy: policyRev, Revision: rev}
		out := c.detached(t.Context(), control, member, &r)
		if r.Result != "pass" || string(out) != "applied check in tree without .satelle\n" {
			t.Fatalf("%s: %+v %q", command, r, out)
		}
		if r.Command != "" {
			t.Fatalf("the recorded command changed: %q", r.Command)
		}
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	// AC4: a policy revision whose scripts hold a symlink runs no check.
	if err := os.Remove(filepath.Join(control, ".satelle/scripts/check.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/true", filepath.Join(control, ".satelle/scripts/check.sh")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "git add -A && git -c user.name=F -c user.email=f@example.com commit -q -m symlink && git rev-parse HEAD")
	cmd.Dir = control
	head, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "ran")
	c := check{name: "unit", command: "touch " + marker + "; sh {scripts}/check.sh", timeout: time.Minute}
	r := factory.CheckResult{Gate: "unit", Result: "pass", Policy: strings.TrimSpace(string(head)), Revision: rev}
	out := c.detached(t.Context(), control, member, &r)
	if r.Result != "wait" || !strings.Contains(string(out), "not a regular file") {
		t.Fatalf("symlinked script: %+v %q", r, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the check ran")
	}
}

func TestAC1CheckCommandIsToldTheControlCheckoutAppliedPolicyBaseAndDriverBinary(t *testing.T) {
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("SATELLE_POLICY", "inherited")
	control, policyRev := fixtureRepo(t, map[string]string{".satelle/satelle.toml": "name = \"x\"\n"})
	member, rev := fixtureRepo(t, map[string]string{"main.go": "package main\n"})
	c := check{name: "integration", command: `echo "$SATELLE_CONTROL|$SATELLE_POLICY|$SATELLE_BASE|$SATELLE_DRIVER_BIN"`, timeout: time.Minute}
	r := factory.CheckResult{Gate: "integration", Result: "pass", Policy: policyRev, Revision: rev, Base: rev}
	out := c.detached(t.Context(), control, member, &r)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if want := control + "|" + policyRev + "|" + rev + "|" + exe + "\n"; r.Result != "pass" || string(out) != want {
		t.Fatalf("%+v: got %q, want %q", r, out, want)
	}
}

func TestAC1ARerunCommandNamingScriptsRunsTheAppliedScripts(t *testing.T) {
	t.Setenv("TMPDIR", testutil.TempDir(t))
	control, policyRev := fixtureRepo(t, map[string]string{".satelle/scripts/rerun.sh": "#!/bin/sh\necho applied rerun of \"$SATELLE_TEST_PACKAGE\" \"$SATELLE_TEST_RUN\"\n"})
	member, rev := fixtureRepo(t, map[string]string{"main.go": "package main\n"})
	for _, rerun := range []string{"sh {scripts}/rerun.sh", "sh \"$SATELLE_SCRIPTS/rerun.sh\""} {
		c := check{name: "unit", command: `printf -- '--- FAIL: TestX (0.00s)\nFAIL\nFAIL\texample.org/m/x\t0.1s\n'; exit 1`, rerunCommand: rerun, timeout: time.Minute}
		r := factory.CheckResult{Gate: "unit", Result: "pass", Policy: policyRev, Revision: rev}
		out := c.detached(t.Context(), control, member, &r)
		if r.Result != "pass" || len(r.Findings) != 1 || !r.Findings[0].Flake ||
			!strings.Contains(string(out), "applied rerun of example.org/m/x ^TestX$") {
			t.Fatalf("%s: %+v\n%s", rerun, r, out)
		}
	}
}
