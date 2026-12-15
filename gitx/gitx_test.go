package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// member is a checkout with a bare origin, one commit on main pushed.
func member(t *testing.T) (checkout, origin string) {
	t.Helper()
	root := testutil.TempDir(t)
	origin = filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	checkout = filepath.Join(root, "member")
	git(t, root, "clone", "-q", origin, checkout)
	git(t, checkout, "checkout", "-q", "-B", "main")
	writeFile(t, filepath.Join(checkout, "README.md"), "x\n")
	git(t, checkout, "add", ".")
	git(t, checkout, "commit", "-q", "-m", "init")
	git(t, checkout, "push", "-q", "origin", "main")
	return physical(checkout), origin
}

func TestParseStatus(t *testing.T) {
	got := parseStatus([]byte(" M a.go\x00?? new file.txt\x00R  to.go\x00from.go\x00!! .satelle/runtime/\x00"))
	want := []Change{{" M", "a.go"}, {"??", "new file.txt"}, {"R ", "to.go"}, {"!!", ".satelle/runtime/"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestTwoStoryWorktreesOfOneMemberAtOnce(t *testing.T) {
	checkout, _ := member(t)
	root := filepath.Join(filepath.Dir(checkout), "member-wt")
	main := git(t, checkout, "rev-parse", "HEAD")
	a, err := EnsureWorktree(checkout, root, "sto_0000000a", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := EnsureWorktree(checkout, root, "sto_0000000b", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []Worktree{a, b} {
		if !w.Created || w.Base != main || w.Start != main || Branch(w.Path) != w.Branch || filepath.Dir(w.Path) != physical(root) {
			t.Fatalf("worktree: %+v", w)
		}
	}
	// Work in one does not show in the other.
	writeFile(t, filepath.Join(a.Path, "a.txt"), "a\n")
	git(t, a.Path, "add", "a.txt")
	staged, err := Staged(a.Path)
	if err != nil || !reflect.DeepEqual(staged, []string{"a.txt"}) {
		t.Fatalf("staged: %v %v", staged, err)
	}
	if changes, _ := Status(b.Path, nil); len(changes) != 0 {
		t.Fatalf("b sees a's change: %+v", changes)
	}
	// Ensuring again reuses the worktree.
	again, err := EnsureWorktree(checkout, root, "sto_0000000a", "main", "")
	if err != nil || again.Created || again.Path != a.Path {
		t.Fatalf("reuse: %+v %v", again, err)
	}
	gd, err := GitDir(a.Path)
	if err != nil || !strings.Contains(gd, filepath.Join(".git", "worktrees")) {
		t.Fatalf("private git dir: %s %v", gd, err)
	}
	if top, _ := TopLevel(filepath.Join(a.Path)); top != a.Path {
		t.Fatalf("top level %s", top)
	}
}

func TestPushWithLeaseAndRemoteTip(t *testing.T) {
	checkout, _ := member(t)
	w, err := EnsureWorktree(checkout, filepath.Join(filepath.Dir(checkout), "wt"), "sto_0000000c", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if tip, err := RemoteTip(w.Path, "origin", w.Branch); err != nil || tip != "" {
		t.Fatalf("absent branch: %q %v", tip, err)
	}
	writeFile(t, filepath.Join(w.Path, "c.txt"), "c\n")
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", "c")
	one := git(t, w.Path, "rev-parse", "HEAD")
	if err := PushWithLease(w.Path, "origin", w.Branch, "", one); err != nil {
		t.Fatal(err)
	}
	if tip, _ := RemoteTip(w.Path, "origin", w.Branch); tip != one {
		t.Fatalf("tip %s", tip)
	}
	// A push expecting the branch absent now fails its lease.
	writeFile(t, filepath.Join(w.Path, "d.txt"), "d\n")
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", "d")
	two := git(t, w.Path, "rev-parse", "HEAD")
	if err := PushWithLease(w.Path, "origin", w.Branch, "", two); err == nil {
		t.Fatal("lease ignored")
	}
	if err := PushWithLease(w.Path, "origin", w.Branch, one, two); err != nil {
		t.Fatal(err)
	}
	if got, err := Fetch(checkout, "origin", w.Branch); err != nil || got != two {
		t.Fatalf("fetch: %s %v", got, err)
	}
	// A recorded tip is where a later worktree of the same branch starts.
	git(t, checkout, "worktree", "remove", "--force", w.Path)
	git(t, checkout, "branch", "-D", w.Branch)
	again, err := EnsureWorktree(checkout, filepath.Join(filepath.Dir(checkout), "wt"), "sto_0000000c", "main", one)
	if err != nil || again.Start != one {
		t.Fatalf("start at recorded tip: %+v %v", again, err)
	}
	if _, err := RemoteTip(checkout+"-nope", "origin", "x"); err == nil {
		t.Fatal("no repository")
	}
}
