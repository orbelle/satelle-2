package policy

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func scriptsGit(t *testing.T, dir string, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// scriptsRepo is a repository whose HEAD commits .satelle/scripts with an
// executable land.sh and a nested helper.
func scriptsRepo(t *testing.T) (repo, rev string) {
	t.Helper()
	repo = testutil.TempDir(t)
	scriptsGit(t, repo, "", "init", "-q", "-b", "main")
	for name, body := range map[string]string{".satelle/scripts/land.sh": "#!/bin/sh\necho applied land \"$@\"\n",
		".satelle/scripts/lib/helper.sh": "echo helper\n", "README.md": "repo\n"} {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(repo, ".satelle/scripts/land.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptsGit(t, repo, "", "add", ".")
	scriptsGit(t, repo, "", "commit", "-q", "-m", "scripts")
	return repo, scriptsGit(t, repo, "", "rev-parse", "HEAD")
}

func privateTemp(t *testing.T) string {
	t.Helper()
	tmp := testutil.TempDir(t)
	t.Setenv("TMPDIR", tmp)
	return tmp
}

func leftovers(t *testing.T, tmp string) []string {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// AC1, AC2: the scripts of a policy revision are written byte for byte
// from Git into a private directory, whatever the working tree holds or
// has checked out, and Remove leaves nothing behind.
func TestMaterialiseScriptsReadsTheRevisionNotTheWorkingTree(t *testing.T) {
	tmp := privateTemp(t)
	repo, rev := scriptsRepo(t)
	applied := scriptsGit(t, repo, "", "show", rev+":.satelle/scripts/land.sh")
	// Another branch is checked out whose land.sh differs, and the working
	// tree carries an uncommitted edit on top.
	scriptsGit(t, repo, "", "checkout", "-q", "-b", "other")
	if err := os.WriteFile(filepath.Join(repo, ".satelle/scripts/land.sh"), []byte("#!/bin/sh\necho branch\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptsGit(t, repo, "", "commit", "-q", "-am", "branch edit")
	if err := os.WriteFile(filepath.Join(repo, ".satelle/scripts/land.sh"), []byte("#!/bin/sh\necho working tree\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := MaterialiseScripts(repo, rev)
	if err != nil {
		t.Fatal(err)
	}
	if s.Revision != rev || !strings.HasPrefix(s.Dir, tmp) {
		t.Fatalf("scripts %+v, want revision %s under %s", s, rev, tmp)
	}
	got, err := os.ReadFile(filepath.Join(s.Dir, "land.sh"))
	if err != nil || !bytes.Equal(bytes.TrimSpace(got), []byte(applied)) {
		t.Fatalf("land.sh %q, want the applied revision's %q: %v", got, applied, err)
	}
	if info, err := os.Stat(filepath.Join(s.Dir, "land.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("land.sh lost its executable bit: %v %v", info, err)
	}
	if info, err := os.Stat(s.Dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("scripts directory is not private: %v %v", info, err)
	}
	if helper, err := os.ReadFile(filepath.Join(s.Dir, "lib", "helper.sh")); err != nil || string(helper) != "echo helper\n" {
		t.Fatalf("nested helper %q: %v", helper, err)
	}
	out, err := exec.Command("sh", "-c", s.Expand("sh {scripts}/land.sh x y"), "probe").CombinedOutput()
	if err != nil || string(out) != "applied land x y\n" {
		t.Fatalf("expanded command ran %q: %v", out, err)
	}
	if s.Env() != "SATELLE_SCRIPTS="+s.Dir {
		t.Fatalf("env %q", s.Env())
	}
	if err := s.Remove(); err != nil {
		t.Fatal(err)
	}
	if left := leftovers(t, tmp); len(left) != 0 {
		t.Fatalf("materialised scripts left behind: %v", left)
	}
}

// AC1: {scripts} is replaced shell-quoted, so a directory with a space or
// a quote stays one word; UsesScripts sees either the placeholder or the
// environment variable.
func TestScriptsPlaceholderIsShellQuoted(t *testing.T) {
	s := &Scripts{Dir: "/tmp/it's here"}
	if got := s.Expand("sh {scripts}/land.sh {sha}"); got != `sh '/tmp/it'\''s here'/land.sh {sha}` {
		t.Fatalf("expanded %q", got)
	}
	for command, want := range map[string]bool{"sh {scripts}/land.sh": true, "make land S=$SATELLE_SCRIPTS": true, "go test ./...": false} {
		if UsesScripts(command) != want {
			t.Errorf("UsesScripts(%q) = %v", command, !want)
		}
	}
	var none *Scripts
	if none.Expand("sh {scripts}/x") != "sh {scripts}/x" || none.Remove() != nil {
		t.Fatal("a nil Scripts changed the command")
	}
}

// AC4: a symlink, a submodule, a path leaving the directory or a
// .satelle/scripts that is not a directory refuses the whole revision and
// leaves nothing behind.
func TestMaterialiseScriptsRefusesSymlinksAndTraversal(t *testing.T) {
	tmp := privateTemp(t)
	repo, rev := scriptsRepo(t)
	blob := scriptsGit(t, repo, "", "rev-parse", rev+":.satelle/scripts/land.sh")
	// commit builds a commit whose .satelle/scripts is the given mktree input.
	commit := func(scripts string, scriptsMode string) string {
		inner := scriptsGit(t, repo, scripts, "mktree")
		kind := "tree"
		if scriptsMode != "040000" {
			kind = "blob"
			inner = blob
		}
		satelle := scriptsGit(t, repo, scriptsMode+" "+kind+" "+inner+"\tscripts\n", "mktree")
		root := scriptsGit(t, repo, "040000 tree "+satelle+"\t.satelle\n", "mktree")
		return scriptsGit(t, repo, "", "commit-tree", root, "-m", "crafted")
	}
	cases := map[string]string{
		"symlink":       commit("100644 blob "+blob+"\tland.sh\n120000 blob "+blob+"\tlink\n", "040000"),
		"traversal":     commit("100644 blob "+blob+"\t..\n", "040000"),
		"submodule":     commit("160000 commit "+rev+"\tsub\n", "040000"),
		"scripts link":  commit("", "120000"),
		"backslash":     commit("100644 blob "+blob+"\t..\\escape\n", "040000"),
		"nested parent": commit("040000 tree "+scriptsGit(t, repo, "100644 blob "+blob+"\t..\n", "mktree")+"\tsub\n", "040000"),
	}
	for name, sha := range cases {
		s, err := MaterialiseScripts(repo, sha)
		if err == nil {
			_ = s.Remove()
			t.Errorf("%s: materialised %s", name, sha)
			continue
		}
		if !strings.Contains(err.Error(), "refusing to materialise scripts") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if left := leftovers(t, tmp); len(left) != 0 {
		t.Fatalf("a refused materialisation left %v", left)
	}
	// A symlink committed the ordinary way is refused too.
	if err := os.Symlink("/etc/passwd", filepath.Join(repo, ".satelle/scripts/passwd")); err != nil {
		t.Fatal(err)
	}
	scriptsGit(t, repo, "", "add", ".")
	scriptsGit(t, repo, "", "commit", "-q", "-m", "a symlink")
	if s, err := MaterialiseScripts(repo, "HEAD"); err == nil || !strings.Contains(err.Error(), "passwd is not a regular file") {
		_ = s.Remove()
		t.Fatalf("committed symlink: %v", err)
	}
}

// A revision without .satelle/scripts gives an empty directory: the
// command decides what a missing script means.
func TestMaterialiseScriptsWithoutScripts(t *testing.T) {
	privateTemp(t)
	repo := testutil.TempDir(t)
	scriptsGit(t, repo, "", "init", "-q")
	scriptsGit(t, repo, "", "commit", "-q", "--allow-empty", "-m", "empty")
	s, err := MaterialiseScripts(repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Remove()
	if entries, _ := os.ReadDir(s.Dir); len(entries) != 0 {
		t.Fatalf("entries %v", entries)
	}
	if _, err := MaterialiseScripts(repo, "no-such-revision"); err == nil {
		t.Fatal("an unknown revision materialised")
	}
}
