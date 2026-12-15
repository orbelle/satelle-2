package gitx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// StoryBranch is the branch an item's worktree works on (SPEC 8.2).
func StoryBranch(item string) string { return "story/" + item }

// Worktree is an item's worktree as Ensure left it.
type Worktree struct {
	Path, Branch string
	// Base is the merge-base of the branch with the member's main, computed
	// on every path (created or reused).
	Base string
	// Start is the commit the worktree was created at ("" when reused).
	Start   string
	Created bool
	// Preserved names the branch that keeps local work found incompatible
	// with the recorded tip ("" when there was none).
	Preserved string
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	if rev == "" {
		return "(none)"
	}
	return rev
}

// EnsureWorktree makes sure the item's worktree exists under root, on
// story/<item>, created from checkout (SPEC 8.2: git -C <checkout> worktree add
// <root>/<item> -b story/<item> origin/main).
//
// recorded is the tip the hub last recorded for the branch ("" before the
// first push). The branch continues from it: a new branch starts at
// recorded, or at the member's main when nothing is recorded (a remote story
// branch the hub never recorded is not adopted; a push meets it as a
// divergence). An existing worktree is reused only when it belongs to the
// checkout's repository and sits on the story branch; an existing branch or
// worktree that does not contain the recorded tip keeps its commits on a new
// stale/<item> branch and is reset to the recorded tip (a dirty worktree is
// refused instead).
func EnsureWorktree(checkout, root, item, main, recorded string) (Worktree, error) {
	branch := StoryBranch(item)
	path := filepath.Join(root, item)
	w := Worktree{Path: path, Branch: branch}
	common, err := CommonDir(checkout)
	if err != nil {
		return w, fmt.Errorf("member checkout %s: %w", checkout, err)
	}
	mainRef := main
	if _, err := Run(checkout, "remote", "get-url", "origin"); err == nil {
		// Offline is not a failure: the local refs are used as they are.
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":refs/remotes/origin/"+main)
		if recorded != "" && !HasCommit(checkout, recorded) {
			_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
		}
		if HasCommit(checkout, "refs/remotes/origin/"+main) {
			mainRef = "refs/remotes/origin/" + main
		}
	}
	if !HasCommit(checkout, mainRef) {
		return w, fmt.Errorf("member checkout %s has no branch %s to start story worktrees from", checkout, main)
	}
	if recorded != "" && !HasCommit(checkout, recorded) {
		return w, fmt.Errorf("the hub recorded %s at %s, which neither %s nor its origin has", branch, short(recorded), checkout)
	}
	info, statErr := os.Stat(path)
	switch {
	case statErr == nil:
		if !info.IsDir() {
			return w, fmt.Errorf("%s exists and is not a directory", path)
		}
		top, err := TopLevel(path)
		if err != nil || top != physical(path) {
			return w, fmt.Errorf("%s exists but is not a git worktree; move it aside", path)
		}
		if c, err := CommonDir(top); err != nil || c != common {
			return w, fmt.Errorf("%s is a worktree of another repository (%s), not of %s; move it aside", path, c, checkout)
		}
		if got := Branch(top); got != branch {
			return w, fmt.Errorf("worktree %s is on %q, not %s", path, got, branch)
		}
		w.Path = top
		if recorded != "" {
			ok, err := IsAncestor(top, recorded, "HEAD")
			if err != nil {
				return w, err
			}
			if !ok {
				if changes, err := Status(top, nil); err != nil || len(changes) > 0 {
					return w, fmt.Errorf("worktree %s has uncommitted changes and does not contain the recorded tip %s; commit or move them aside, then open again", top, short(recorded))
				}
				head, err := Commit(top, "HEAD")
				if err != nil {
					return w, err
				}
				if w.Preserved, err = KeepRef(top, "stale/"+item, head); err != nil {
					return w, err
				}
				if _, err := Run(top, "reset", "--quiet", "--hard", recorded); err != nil {
					return w, err
				}
			}
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := os.MkdirAll(root, 0o755); err != nil {
			return w, err
		}
		if HasCommit(checkout, "refs/heads/"+branch) {
			if recorded != "" {
				ok, err := IsAncestor(checkout, recorded, "refs/heads/"+branch)
				if err != nil {
					return w, err
				}
				if !ok {
					tip, err := Commit(checkout, "refs/heads/"+branch)
					if err != nil {
						return w, err
					}
					if w.Preserved, err = KeepRef(checkout, "stale/"+item, tip); err != nil {
						return w, err
					}
					if _, err := Run(checkout, "branch", "--quiet", "--force", branch, recorded); err != nil {
						return w, err
					}
				}
			}
			if _, err := Run(checkout, "worktree", "add", "--quiet", path, branch); err != nil {
				return w, err
			}
		} else {
			start := mainRef
			if recorded != "" {
				start = recorded
			}
			sha, err := Commit(checkout, start)
			if err != nil {
				return w, err
			}
			if _, err := Run(checkout, "worktree", "add", "--quiet", "--no-track", "-b", branch, path, sha); err != nil {
				return w, err
			}
			w.Start = sha
		}
		w.Created = true
		top, err := TopLevel(path)
		if err != nil {
			return w, err
		}
		w.Path = top
	default:
		return w, statErr
	}
	base, err := Run(w.Path, "merge-base", "HEAD", mainRef)
	if err != nil || base == "" {
		return w, fmt.Errorf("%s shares no history with %s, so it has no base", branch, main)
	}
	w.Base = base
	return w, nil
}

// IsAncestor reports whether commit a is an ancestor of (or equal to) b.
func IsAncestor(dir, a, b string) (bool, error) {
	_, err := Run(dir, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var ge *Error
	if errors.As(err, &ge) {
		if exit, ok := ge.Err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
			return false, nil
		}
	}
	return false, err
}

// KeepRef creates branch name at sha without ever replacing an existing
// branch: a name already at sha is reused, one at another commit is kept and
// the next free name-2, name-3, ... is used. It returns the branch name.
func KeepRef(dir, name, sha string) (string, error) {
	for i := 1; i <= 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s-%d", name, i)
		}
		if got, err := Commit(dir, "refs/heads/"+n); err == nil {
			if got == sha {
				return n, nil
			}
			continue
		}
		// update-ref with an empty old value creates only if absent.
		if _, err := Run(dir, "update-ref", "refs/heads/"+n, sha, ""); err == nil {
			return n, nil
		}
	}
	return "", fmt.Errorf("no free branch name for %s", name)
}
