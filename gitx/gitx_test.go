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

func commitFile(t *testing.T, dir, name string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), name+"\n")
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", name)
	return git(t, dir, "rev-parse", "HEAD")
}

// Rework item 6: a reused worktree must be the member's and contain the
// recorded tip; local work that does not is kept on stale/<item> and the
// branch resumes from the recorded tip. A dirty one is refused. The base is
// computed on every path, so an interrupted first open still has one.
func TestReusedWorktreeChecksRepositoryAndRecordedTip(t *testing.T) {
	checkout, _ := member(t)
	root := filepath.Join(filepath.Dir(checkout), "wt")
	main := git(t, checkout, "rev-parse", "HEAD")
	id := "sto_0000000d"
	w, err := EnsureWorktree(checkout, root, id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	// An interrupted first open: the worktree exists, nothing was recorded.
	again, err := EnsureWorktree(checkout, root, id, "main", "")
	if err != nil || again.Created || again.Base != main {
		t.Fatalf("reuse must compute the base: %+v %v", again, err)
	}
	// The recorded tip went another way (pushed from elsewhere).
	stale := commitFile(t, w.Path, "stale.txt")
	git(t, checkout, "switch", "-q", "-c", "elsewhere", main)
	recorded := commitFile(t, checkout, "recorded.txt")
	git(t, checkout, "switch", "-q", "main")
	writeFile(t, filepath.Join(w.Path, "dirty.txt"), "d\n")
	if _, err := EnsureWorktree(checkout, root, id, "main", recorded); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("a dirty incompatible worktree was reused: %v", err)
	}
	os.Remove(filepath.Join(w.Path, "dirty.txt"))
	got, err := EnsureWorktree(checkout, root, id, "main", recorded)
	if err != nil || got.Preserved != "stale/"+id || git(t, w.Path, "rev-parse", "HEAD") != recorded ||
		git(t, checkout, "rev-parse", "stale/"+id) != stale || got.Base != main {
		t.Fatalf("resume from the recorded tip: %+v %v", got, err)
	}
	// A local branch (no worktree) behind the recorded tip is kept too, and
	// an existing stale/ branch is never replaced.
	git(t, checkout, "worktree", "remove", "--force", w.Path)
	git(t, checkout, "branch", "--force", StoryBranch(id), stale)
	other := commitFile(t, checkout, "other.txt") // main moves on; stale/ is kept as it was
	git(t, checkout, "branch", "--force", StoryBranch(id), other)
	got, err = EnsureWorktree(checkout, root, id, "main", recorded)
	if err != nil || got.Preserved != "stale/"+id+"-2" || git(t, checkout, "rev-parse", "stale/"+id) != stale ||
		git(t, checkout, "rev-parse", "stale/"+id+"-2") != other || git(t, got.Path, "rev-parse", "HEAD") != recorded {
		t.Fatalf("branch behind the recorded tip: %+v %v", got, err)
	}
	// A worktree of another repository at the path is refused.
	foreign, _ := member(t)
	id2 := "sto_0000000e"
	git(t, foreign, "worktree", "add", "-q", "-b", StoryBranch(id2), filepath.Join(root, id2))
	if _, err := EnsureWorktree(checkout, root, id2, "main", ""); err == nil || !strings.Contains(err.Error(), "another repository") {
		t.Fatalf("reused another repository's worktree: %v", err)
	}
}

// Rework item 7: a story branch on origin that the hub never recorded is not
// where a new worktree starts.
func TestUnrecordedRemoteBranchIsNotAdopted(t *testing.T) {
	checkout, _ := member(t)
	main := git(t, checkout, "rev-parse", "HEAD")
	id := "sto_0000000f"
	git(t, checkout, "switch", "-q", "-c", "foreign")
	commitFile(t, checkout, "foreign.txt")
	git(t, checkout, "push", "-q", "origin", "foreign:"+StoryBranch(id))
	git(t, checkout, "switch", "-q", "main")
	git(t, checkout, "branch", "-q", "-D", "foreign")
	w, err := EnsureWorktree(checkout, filepath.Join(filepath.Dir(checkout), "wt"), id, "main", "")
	if err != nil || w.Start != main {
		t.Fatalf("started from an unrecorded remote branch: %+v %v", w, err)
	}
}

func TestKeepRefNeverReplaces(t *testing.T) {
	checkout, _ := member(t)
	a := git(t, checkout, "rev-parse", "HEAD")
	b := commitFile(t, checkout, "b.txt")
	for _, c := range []struct{ sha, want string }{{a, "orphan/x"}, {a, "orphan/x"}, {b, "orphan/x-2"}} {
		if got, err := KeepRef(checkout, "orphan/x", c.sha); err != nil || got != c.want {
			t.Fatalf("keep %s: %s %v", c.sha, got, err)
		}
	}
	if git(t, checkout, "rev-parse", "orphan/x") != a {
		t.Fatal("orphan/x was replaced")
	}
}

// Rework item 11: only the story branch is published, even when
// push.followTags would carry a reachable annotated tag.
func TestPushPublishesNoTags(t *testing.T) {
	checkout, origin := member(t)
	w, err := EnsureWorktree(checkout, filepath.Join(filepath.Dir(checkout), "wt"), "sto_00000010", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	head := commitFile(t, w.Path, "t.txt")
	git(t, w.Path, "tag", "-a", "-m", "private", "v9.9.9", head)
	git(t, checkout, "config", "push.followTags", "true")
	if err := PushWithLease(w.Path, "origin", w.Branch, "", head); err != nil {
		t.Fatal(err)
	}
	if tags := git(t, origin, "tag", "--list"); tags != "" {
		t.Fatalf("tags published with the story branch: %q", tags)
	}
}
