package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// StoryBranch is the branch an item's worktree works on (SPEC 8.2).
func StoryBranch(item string) string { return "story/" + item }

// Worktree is an item's worktree as Ensure left it.
type Worktree struct {
	Path, Branch string
	// Base is the commit on the member's main the branch started from; it is
	// set only when Ensure created the branch.
	Base string
	// Start is the commit the worktree was created at ("" when reused).
	Start   string
	Created bool
}

// EnsureWorktree makes sure the item's worktree exists under root, on
// story/<item>, created from checkout (SPEC 8.2: git -C <checkout> worktree add
// <root>/<item> -b story/<item> origin/main). An existing worktree there is
// reused. A branch that exists already is checked out as it is; otherwise the
// branch starts at recorded (the tip the hub last recorded for the branch)
// when that commit is present, else at the remote's story branch, else at the
// member's main (origin's, when the checkout has an origin remote).
func EnsureWorktree(checkout, root, item, main, recorded string) (Worktree, error) {
	branch := StoryBranch(item)
	path := filepath.Join(root, item)
	w := Worktree{Path: path, Branch: branch}
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return w, fmt.Errorf("%s exists and is not a directory", path)
		}
		top, err := TopLevel(path)
		if err != nil || top != physical(path) {
			return w, fmt.Errorf("%s exists but is not a git worktree; move it aside", path)
		}
		if got := Branch(path); got != branch {
			return w, fmt.Errorf("worktree %s is on %q, not %s", path, got, branch)
		}
		w.Path = top
		return w, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return w, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return w, err
	}
	mainRef := main
	if _, err := Run(checkout, "remote", "get-url", "origin"); err == nil {
		// Offline is not a failure: the local refs are used as they are.
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":refs/remotes/origin/"+main)
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
		if HasCommit(checkout, "refs/remotes/origin/"+main) {
			mainRef = "refs/remotes/origin/" + main
		}
	}
	if !HasCommit(checkout, mainRef) {
		return w, fmt.Errorf("member checkout %s has no branch %s to start story worktrees from", checkout, main)
	}
	if HasCommit(checkout, "refs/heads/"+branch) {
		if _, err := Run(checkout, "worktree", "add", "--quiet", path, branch); err != nil {
			return w, err
		}
	} else {
		start := mainRef
		switch {
		case recorded != "" && HasCommit(checkout, recorded):
			start = recorded
		case HasCommit(checkout, "refs/remotes/origin/"+branch):
			start = "refs/remotes/origin/" + branch
		}
		sha, err := Commit(checkout, start)
		if err != nil {
			return w, err
		}
		if _, err := Run(checkout, "worktree", "add", "--quiet", "--no-track", "-b", branch, path, sha); err != nil {
			return w, err
		}
		w.Start = sha
		if base, err := Run(checkout, "merge-base", sha, mainRef); err == nil {
			w.Base = base
		}
	}
	w.Created = true
	top, err := TopLevel(path)
	if err != nil {
		return w, err
	}
	w.Path = top
	return w, nil
}
