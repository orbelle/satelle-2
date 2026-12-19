package integration

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

func (x *rebaseFixture) codedElsewhereAfterThisHostPrepared(title string) (string, string, string) {
	x.t.Helper()
	var tree string
	id, rev := x.codedWith(title, map[string]string{"advanced.txt": "advanced elsewhere\n"}, "dev", false, func(id string, _ uint64) {
		w, err := gitx.EnsureWorktree(x.repo, x.wt, id, "main", "")
		if err != nil {
			x.t.Fatal(err)
		}
		tree = w.Path
	})
	return id, rev, tree
}

func TestWorktreeBehindAC3ASecondCloneAdvancesTheBranchAndTheNextSweepFastForwardsAndRunsTheStation(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, rev, tree := x.codedElsewhereAfterThisHostPrepared("Advanced on another host")
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head == rev {
		t.Fatalf("this host's worktree already at %s", rev)
	}
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Hold != nil || it.Station != "approved" || it.Git.Pushed != rev {
		t.Fatalf("%s at %s, hold %+v, pushed %s (want %s)\n%s", id, it.Station, it.Hold, it.Git.Pushed, rev, x.log)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != rev {
		t.Fatalf("this host's worktree at %s, not fast-forwarded to %s", head, rev)
	}
	if rebases := events(s, id, factory.OpRebase); len(rebases) != 1 {
		t.Fatalf("the update station did not run: %+v\n%s", rebases, x.log)
	}
}

func TestWorktreeBehindAC2ADirtyWorktreeIsLeftAndTheStoryHeldWithTheCauseAndPaths(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, _, tree := x.codedElsewhereAfterThisHostPrepared("Advanced while this host has local edits")
	before := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(tree, "README.md"), "edited here\n")
	x.sweep()
	it := x.state().Items[id]
	if it.Hold == nil || it.Station != "update" {
		t.Fatalf("%s not held at update: %+v\n%s", id, it.Hold, x.log)
	}
	var ev struct {
		Why, Blocked, Worktree string
		Paths                  []string
	}
	if err := json.Unmarshal([]byte(it.Hold.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Blocked != gitx.BlockedUncommitted || ev.Worktree != tree || !slices.Equal(ev.Paths, []string{"README.md"}) || !strings.Contains(ev.Why, "README.md") {
		t.Fatalf("hold evidence %s", it.Hold.Evidence)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != before {
		t.Fatalf("the dirty worktree moved to %s", head)
	}
	if status := strings.TrimSpace(git(t, tree, "status", "--porcelain")); status != "M README.md" {
		t.Fatalf("the worktree changed: %q", status)
	}
}
