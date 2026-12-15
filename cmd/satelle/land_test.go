package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

// AC2: satelle land runs the station's land command with {scripts} and
// SATELLE_SCRIPTS naming the applied policy revision's .satelle/scripts,
// read from Git: an uncommitted edit and another branch checked out in the
// control repository's working tree never run.
func TestLandRunsTheAppliedRevisionsScript(t *testing.T) {
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	repo := testutil.TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := gitCmd(repo, args...)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	script := filepath.Join(repo, ".satelle", "scripts", "land.sh")
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	applied := "#!/bin/sh\necho \"applied $1 $SATELLE_ITEM\"\ncat \"$SATELLE_SCRIPTS/land.sh\"\n"
	write(applied)
	git("add", ".")
	git("commit", "-q", "-m", "policy")
	rev := git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "other")
	write("#!/bin/sh\necho other branch\n")
	git("commit", "-q", "-am", "other")
	write("#!/bin/sh\necho working tree\n")
	out := filepath.Join(testutil.TempDir(t), "out")
	if err := runLand(t.Context(), repo, rev, "sh {scripts}/land.sh \"$1\" > "+out, "sto_1"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "applied sto_1 sto_1\n"+applied {
		t.Fatalf("ran %q, want the applied revision's script: %v", got, err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("the private scripts directory was kept: %v", left)
	}
	// A command without {scripts} or SATELLE_SCRIPTS materialises nothing.
	if err := runLand(t.Context(), repo, "no-such-revision", "true", "sto_1"); err != nil {
		t.Fatal(err)
	}
	// AC4: a symlink in the revision's scripts refuses the command unrun.
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/true", script); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "symlink")
	marker := filepath.Join(repo, "ran")
	err = runLand(t.Context(), repo, git("rev-parse", "HEAD"), "touch ran; sh {scripts}/land.sh", "sto_1")
	if err == nil || !strings.Contains(err.Error(), "land command not run") {
		t.Fatalf("symlinked script: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the land command ran")
	}
}
