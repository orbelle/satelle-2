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
	id, rev, tree := x.codedElsewhereAfterThisHostPrepared("Advanced while this host has local edits")
	before := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(tree, "README.md"), "edited here\n")
	x.sweep()
	it := x.state().Items[id]
	if it.Hold == nil || it.Station != "update" {
		t.Fatalf("%s not held at update: %+v\n%s", id, it.Hold, x.log)
	}
	ev := blockedHold(t, it)
	if ev.Blocked != gitx.BlockedUncommitted || ev.Worktree != tree || !slices.Equal(ev.Paths, []string{"README.md"}) || !strings.Contains(ev.Why, "README.md") {
		t.Fatalf("hold evidence %s", it.Hold.Evidence)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != before {
		t.Fatalf("the dirty worktree moved to %s", head)
	}
	if status := strings.TrimSpace(git(t, tree, "status", "--porcelain")); status != "M README.md" {
		t.Fatalf("the worktree changed: %q", status)
	}
	x.sweep()
	s := x.state()
	if it := s.Items[id]; it.Hold == nil || len(events(s, id, factory.OpHoldReleased)) != 0 {
		t.Fatalf("the next sweep released the hold of a worktree that still blocks: %+v\n%s", it.Hold, x.log)
	}
	git(t, tree, "checkout", "--", "README.md")
	x.sweep()
	if it := x.state().Items[id]; it.Hold != nil {
		t.Fatalf("the hold stayed once the worktree was clean: %+v\n%s", it.Hold, x.log)
	}
	x.sweep()
	if it := x.state().Items[id]; it.Station != "approved" || it.Hold != nil {
		t.Fatalf("%s at %s, hold %+v after the worktree was cleaned\n%s", id, it.Station, it.Hold, x.log)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != rev {
		t.Fatalf("this host's worktree at %s, not fast-forwarded to %s", head, rev)
	}
}

func TestWorktreeBehindAC2AWorktreeWithCommitsTheRecordedTipLacksIsLeftAndTheStoryHeldAtUpdate(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, _, tree := x.codedElsewhereAfterThisHostPrepared("Advanced while this host committed locally")
	writeFile(t, filepath.Join(tree, "local.txt"), "local\n")
	git(t, tree, "add", "local.txt")
	git(t, tree, "commit", "-q", "-m", "local")
	local := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	x.sweep()
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Hold == nil || it.Station != "update" || len(events(s, id, factory.OpHoldReleased)) != 0 {
		t.Fatalf("%s not held at update: %+v\n%s", id, it.Hold, x.log)
	}
	ev := blockedHold(t, it)
	if ev.Blocked != gitx.BlockedDiverged || ev.Worktree != tree || !slices.Contains(ev.Paths, "local.txt") {
		t.Fatalf("hold evidence %s", it.Hold.Evidence)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != local {
		t.Fatalf("the diverged worktree moved to %s", head)
	}
}

type blockedEvidence struct {
	Why, Blocked, Worktree string
	Paths                  []string
}

func blockedHold(t *testing.T, it *factory.Item) blockedEvidence {
	t.Helper()
	var ev blockedEvidence
	if err := json.Unmarshal([]byte(it.Hold.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func (x *rebaseFixture) atCodeAdvancedElsewhere(title string) (string, string, string) {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := x.f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	here, err := gitx.EnsureWorktree(x.repo, x.wt, id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("dev", id, epoch, elsewhere.Branch, elsewhere.Base); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(elsewhere.Path, "advanced.txt"), "advanced elsewhere\n")
	git(t, elsewhere.Path, "add", ".")
	git(t, elsewhere.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, elsewhere.Path, "rev-parse", "HEAD"))
	if err := x.f.Push("dev", id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, elsewhere.Path, "push", "-q", "origin", "HEAD:refs/heads/"+elsewhere.Branch)
	if err := x.f.PushConfirmed("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Release("dev", id, epoch); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "code" || it.Lease != nil || it.Git.Pushed != rev {
		t.Fatalf("%s at %s, lease %+v, pushed %s", id, it.Station, it.Lease, it.Git.Pushed)
	}
	return id, rev, here.Path
}

func TestWorktreeBehindAC2ADirtyWorktreeHoldsTheStoryAtItsAgentStationBeforeAnySessionStarts(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, _, tree := x.atCodeAdvancedElsewhere("Advanced at code while this host has local edits")
	before := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(tree, "README.md"), "edited here\n")
	x.sweep()
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Hold == nil || it.Station != "code" || len(events(s, id, factory.OpHoldReleased)) != 0 || len(events(s, id, factory.OpLapse)) != 0 {
		t.Fatalf("%s not held at code without a lapse: %+v\n%s", id, it.Hold, x.log)
	}
	ev := blockedHold(t, it)
	if ev.Blocked != gitx.BlockedUncommitted || ev.Worktree != tree || !slices.Equal(ev.Paths, []string{"README.md"}) || !strings.Contains(ev.Why, "README.md") {
		t.Fatalf("hold evidence %s", it.Hold.Evidence)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != before {
		t.Fatalf("the dirty worktree moved to %s", head)
	}
	git(t, tree, "checkout", "--", "README.md")
	x.sweep()
	x.sweep()
	if it := x.state().Items[id]; it.Hold != nil {
		t.Fatalf("the hold stayed once the worktree was clean: %+v\n%s", it.Hold, x.log)
	}
}

func TestWorktreeBehindAC2AWorktreeWithCommitsTheRecordedTipLacksHoldsTheStoryAtItsAgentStation(t *testing.T) {
	t.Parallel()
	x := rebaseRepo(t)
	id, _, tree := x.atCodeAdvancedElsewhere("Advanced at code while this host committed locally")
	writeFile(t, filepath.Join(tree, "local.txt"), "local\n")
	git(t, tree, "add", "local.txt")
	git(t, tree, "commit", "-q", "-m", "local")
	local := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD"))
	x.sweep()
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Hold == nil || it.Station != "code" || len(events(s, id, factory.OpHoldReleased)) != 0 {
		t.Fatalf("%s not held at code: %+v\n%s", id, it.Hold, x.log)
	}
	if ev := blockedHold(t, it); ev.Blocked != gitx.BlockedDiverged || !slices.Contains(ev.Paths, "local.txt") {
		t.Fatalf("hold evidence %s", it.Hold.Evidence)
	}
	if head := strings.TrimSpace(git(t, tree, "rev-parse", "HEAD")); head != local {
		t.Fatalf("the diverged worktree moved to %s", head)
	}
}
