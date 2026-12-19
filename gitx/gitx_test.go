package gitx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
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

// Rework item 6 (round 2): a reused worktree must be the member's and
// contain the recorded tip. One that does not is refused and never modified,
// down to its ignored files, even when the recorded tip tracks the same
// path. The base is computed on every path, so an interrupted first open
// still has one.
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
	// The old tree ignores config.local and holds a local copy; the recorded
	// tip (pushed from elsewhere) tracks config.local with other bytes.
	writeFile(t, filepath.Join(w.Path, ".gitignore"), "config.local\n")
	git(t, w.Path, "add", ".gitignore")
	git(t, w.Path, "commit", "-q", "-m", "ignore")
	stale := git(t, w.Path, "rev-parse", "HEAD")
	local := []byte("token = local-only\n")
	if err := os.WriteFile(filepath.Join(w.Path, "config.local"), local, 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, checkout, "switch", "-q", "-c", "elsewhere", main)
	recorded := commitFile(t, checkout, "config.local")
	git(t, checkout, "switch", "-q", "main")
	if _, err := EnsureWorktree(checkout, root, id, "main", recorded); err == nil || !strings.Contains(err.Error(), "left exactly as it is") {
		t.Fatalf("an incompatible worktree was reused: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(w.Path, "config.local")); err != nil || string(got) != string(local) {
		t.Fatalf("the ignored local file changed: %q %v", got, err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != stale {
		t.Fatalf("the refused worktree moved to %s", head)
	}
	// The advertised recovery works as written: move the tree aside, rename
	// its branch to the named unused preservation branch (an earlier
	// stale/<id> exists, so it is stale/<id>-2), and open again.
	git(t, checkout, "branch", "-q", "stale/"+id, main)
	_, err = EnsureWorktree(checkout, root, id, "main", recorded)
	m := regexp.MustCompile(`run: git -C (\S+) worktree move (\S+) (\S+) && git -C (\S+) branch -m (\S+) (\S+);`).FindStringSubmatch(fmt.Sprint(err))
	if m == nil || m[1] != checkout || m[2] != w.Path || m[3] != m[4] || m[5] != StoryBranch(id) || m[6] != "stale/"+id+"-2" {
		t.Fatalf("recovery instruction: %v", err)
	}
	aside := m[3]
	git(t, m[1], "worktree", "move", m[2], aside)
	git(t, aside, "branch", "-m", m[5], m[6])
	got, err := EnsureWorktree(checkout, root, id, "main", recorded)
	if err != nil || !got.Created || got.Path != w.Path || git(t, got.Path, "rev-parse", "HEAD") != recorded || got.Base != main {
		t.Fatalf("fresh worktree from the recorded tip: %+v %v", got, err)
	}
	if b, err := os.ReadFile(filepath.Join(aside, "config.local")); err != nil || string(b) != string(local) {
		t.Fatalf("the moved tree lost its ignored bytes: %q %v", b, err)
	}
	if git(t, aside, "rev-parse", "HEAD") != stale || git(t, checkout, "rev-parse", "stale/"+id+"-2") != stale ||
		git(t, checkout, "rev-parse", "stale/"+id) != main {
		t.Fatal("the moved tree or an existing branch changed")
	}
	// A local story branch with no worktree that lacks the recorded tip keeps
	// its commits on stale/<id> (never over an existing branch) and moves.
	id3 := "sto_0000000f"
	git(t, checkout, "branch", "-q", StoryBranch(id3), stale)
	git(t, checkout, "branch", "-q", "stale/"+id3, main)
	got, err = EnsureWorktree(checkout, root, id3, "main", recorded)
	if err != nil || got.Preserved != "stale/"+id3+"-2" || git(t, checkout, "rev-parse", "stale/"+id3+"-2") != stale ||
		git(t, got.Path, "rev-parse", "HEAD") != recorded {
		t.Fatalf("branch without a worktree: %+v %v", got, err)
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

// S22 rework, must-fix 3: Fetch never reads the shared FETCH_HEAD. Other
// fetches in the same repository (a story worktree, a land command) run
// all the while and write FETCH_HEAD; every Fetch of main still returns
// main's commit, and leaves no ref of its own behind.
func TestFetchReadsItsOwnRefNotFetchHead(t *testing.T) {
	checkout, _ := member(t)
	main := git(t, checkout, "rev-parse", "HEAD")
	git(t, checkout, "checkout", "-q", "-b", "other")
	other := commitFile(t, checkout, "other.txt")
	git(t, checkout, "push", "-q", "origin", "other")
	git(t, checkout, "checkout", "-q", "main")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = exec.Command("git", "-C", checkout, "fetch", "-q", "--no-tags", "origin", "refs/heads/other").Run()
			}
		}()
	}
	var bad []string
	for i := range 60 {
		got, err := Fetch(checkout, "origin", "main")
		if err != nil || got != main {
			bad = append(bad, fmt.Sprintf("fetch %d: %s %v", i, got, err))
		}
	}
	close(stop)
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("Fetch of main (%s) returned another commit (other is %s): %v", main, other, bad)
	}
	if refs := git(t, checkout, "for-each-ref", "refs/satelle"); refs != "" {
		t.Fatalf("Fetch left refs behind: %s", refs)
	}
}

func TestAC2MergeConflictsNamesTheConflictingFilesAndTouchesNoTree(t *testing.T) {
	checkout, _ := member(t)
	git(t, checkout, "checkout", "-q", "-b", "story")
	writeFile(t, filepath.Join(checkout, "README.md"), "story\n")
	writeFile(t, filepath.Join(checkout, "a b.go"), "story\n")
	git(t, checkout, "add", ".")
	git(t, checkout, "commit", "-q", "-m", "story")
	story := git(t, checkout, "rev-parse", "HEAD")
	git(t, checkout, "checkout", "-q", "main")
	writeFile(t, filepath.Join(checkout, "README.md"), "main\n")
	writeFile(t, filepath.Join(checkout, "a b.go"), "main\n")
	git(t, checkout, "add", ".")
	git(t, checkout, "commit", "-q", "-m", "main")
	main := git(t, checkout, "rev-parse", "HEAD")
	paths, err := MergeConflicts(checkout, main, story)
	if err != nil || !reflect.DeepEqual(paths, []string{"README.md", "a b.go"}) {
		t.Fatalf("conflicts %q %v", paths, err)
	}
	if status := git(t, checkout, "status", "--porcelain"); status != "" || git(t, checkout, "rev-parse", "HEAD") != main {
		t.Fatalf("the trial merge touched the tree: %q", status)
	}
	git(t, checkout, "checkout", "-q", "story")
	git(t, checkout, "merge", "-q", "-X", "ours", "-m", "resolved", main)
	resolved := git(t, checkout, "rev-parse", "HEAD")
	if paths, err := MergeConflicts(checkout, main, resolved); err != nil || len(paths) != 0 {
		t.Fatalf("a resolved branch conflicts %q %v", paths, err)
	}
	if _, err := MergeConflicts(checkout, main, strings.Repeat("9", 40)); err == nil {
		t.Fatal("an unknown commit merged")
	}
}

func TestAC2ConfigEntryNamesOnlyTheEnvironmentConfigurationEntries(t *testing.T) {
	for kv, want := range map[string]bool{
		"GIT_CONFIG_COUNT=1":          true,
		"GIT_CONFIG_KEY_0=core.fsync": true,
		"GIT_CONFIG_VALUE_12=none":    true,
		"GIT_CONFIG_KEY_=core.fsync":  false,
		"GIT_CONFIG_KEY_X=core.fsync": false,
		"GIT_CONFIG_PARAMETERS='a'":   false,
		"GIT_CONFIG_GLOBAL=/tmp/x":    false,
		"GIT_DIR=/elsewhere":          false,
		"GIT_CONFIG_COUNTX=1":         false,
	} {
		if got := ConfigEntry(kv); got != want {
			t.Errorf("AC2: ConfigEntry(%q) = %v, want %v", kv, got, want)
		}
	}
}

func storyBehind(t *testing.T) (checkout, root, id, behind, recorded string, w Worktree) {
	t.Helper()
	checkout, origin := member(t)
	root = filepath.Join(filepath.Dir(checkout), "wt")
	id = "sto_000000ff"
	w, err := EnsureWorktree(checkout, root, id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	behind = git(t, w.Path, "rev-parse", "HEAD")
	other := filepath.Join(filepath.Dir(checkout), "other")
	git(t, filepath.Dir(checkout), "clone", "-q", origin, other)
	git(t, other, "switch", "-q", "-c", StoryBranch(id))
	recorded = commitFile(t, other, "advanced.txt")
	git(t, other, "push", "-q", "origin", StoryBranch(id))
	return checkout, root, id, behind, recorded, w
}

func TestEnsureWorktreeAC1FastForwardsACleanWorktreeBehindTheRecordedTip(t *testing.T) {
	checkout, root, id, _, recorded, w := storyBehind(t)
	got, err := EnsureWorktree(checkout, root, id, "main", recorded)
	if err != nil || got.Created || got.Path != w.Path {
		t.Fatalf("reuse: %+v %v", got, err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != recorded {
		t.Fatalf("worktree at %s, not the recorded tip %s", head, recorded)
	}
	if _, err := os.Stat(filepath.Join(w.Path, "advanced.txt")); err != nil {
		t.Fatalf("the fast-forwarded tree lacks the advanced file: %v", err)
	}
}

func TestEnsureWorktreeAC2LeavesADirtyWorktreeAndNamesThePaths(t *testing.T) {
	checkout, root, id, behind, recorded, w := storyBehind(t)
	writeFile(t, filepath.Join(w.Path, "README.md"), "edited\n")
	writeFile(t, filepath.Join(w.Path, "notes.txt"), "untracked\n")
	_, err := EnsureWorktree(checkout, root, id, "main", recorded)
	var blocked *WorktreeBlocked
	if !errors.As(err, &blocked) || blocked.Cause != BlockedUncommitted || blocked.Path != w.Path || blocked.Recorded != recorded {
		t.Fatalf("a dirty worktree was not refused as blocked: %v", err)
	}
	if !reflect.DeepEqual(blocked.Paths, []string{"README.md", "notes.txt"}) {
		t.Fatalf("paths %v", blocked.Paths)
	}
	if !strings.Contains(err.Error(), "README.md") || !strings.Contains(err.Error(), "left exactly as it is") {
		t.Fatalf("message %v", err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != behind {
		t.Fatalf("the dirty worktree moved to %s", head)
	}
	if b, _ := os.ReadFile(filepath.Join(w.Path, "README.md")); string(b) != "edited\n" {
		t.Fatalf("the uncommitted change was lost: %q", b)
	}
}

func TestEnsureWorktreeAC2LeavesAWorktreeWithCommitsTheRecordedTipLacks(t *testing.T) {
	checkout, root, id, _, recorded, w := storyBehind(t)
	local := commitFile(t, w.Path, "local.txt")
	_, err := EnsureWorktree(checkout, root, id, "main", recorded)
	var blocked *WorktreeBlocked
	if !errors.As(err, &blocked) || blocked.Cause != BlockedDiverged || !reflect.DeepEqual(blocked.Paths, []string{"local.txt"}) {
		t.Fatalf("a diverged worktree was not refused as blocked: %v", err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != local {
		t.Fatalf("the diverged worktree moved to %s", head)
	}
}

func TestCheckWorktreeAC2NamesWhatBlocksAndNeverMovesTheWorktree(t *testing.T) {
	checkout, root, id, behind, recorded, w := storyBehind(t)
	if blocked, err := CheckWorktree(checkout, root, id, recorded); err != nil || blocked != nil {
		t.Fatalf("a clean worktree behind the recorded tip is reported as blocked: %v %v", blocked, err)
	}
	writeFile(t, filepath.Join(w.Path, "README.md"), "edited\n")
	blocked, err := CheckWorktree(checkout, root, id, recorded)
	if err != nil || blocked == nil || blocked.Cause != BlockedUncommitted || !reflect.DeepEqual(blocked.Paths, []string{"README.md"}) {
		t.Fatalf("a dirty worktree is not reported: %+v %v", blocked, err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != behind {
		t.Fatalf("the check moved the worktree to %s", head)
	}
	if blocked, err := CheckWorktree(checkout, root, "sto_000000fe", recorded); err != nil || blocked != nil {
		t.Fatalf("a story with no worktree is reported as blocked: %v %v", blocked, err)
	}
}

func TestCheckWorktreeAC2LeavesAWorktreeOfAnotherRepositoryToEnsureWorktreeToRefuse(t *testing.T) {
	checkout, root, id, behind, recorded, w := storyBehind(t)
	git(t, checkout, "worktree", "remove", "--force", w.Path)
	other := filepath.Join(filepath.Dir(checkout), "other")
	git(t, other, "switch", "-q", "main")
	git(t, other, "worktree", "add", "-q", "-B", StoryBranch(id), w.Path, behind)
	writeFile(t, filepath.Join(w.Path, "README.md"), "edited\n")
	if blocked, err := CheckWorktree(checkout, root, id, recorded); err != nil || blocked != nil {
		t.Fatalf("a worktree of another repository is reported as this member's: %+v %v", blocked, err)
	}
	_, err := EnsureWorktree(checkout, root, id, "main", recorded)
	var blocked *WorktreeBlocked
	if err == nil || errors.As(err, &blocked) || !strings.Contains(err.Error(), "another repository") {
		t.Fatalf("the repository mismatch is not reported: %v", err)
	}
}

func TestCheckWorktreeAC2NamesThePathsOfAWorktreeSharingNoHistoryWithTheRecordedTip(t *testing.T) {
	checkout, root, id, _, recorded, w := storyBehind(t)
	orphan := git(t, w.Path, "commit-tree", "HEAD^{tree}", "-m", "orphan")
	git(t, w.Path, "reset", "-q", "--hard", orphan)
	blocked, err := CheckWorktree(checkout, root, id, recorded)
	if err != nil || blocked == nil || blocked.Cause != BlockedDiverged || !reflect.DeepEqual(blocked.Paths, []string{"README.md"}) {
		t.Fatalf("a worktree with no merge base is not reported with its paths: %+v %v", blocked, err)
	}
	if head := git(t, w.Path, "rev-parse", "HEAD"); head != orphan {
		t.Fatalf("the check moved the worktree to %s", head)
	}
}
