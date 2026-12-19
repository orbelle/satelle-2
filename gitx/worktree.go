package gitx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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
				if err := fastForward(checkout, top, item, branch, recorded); err != nil {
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

type WorktreeBlocked struct {
	Path, Recorded, Cause string
	Paths                 []string
	Recovery              string
}

const (
	BlockedUncommitted = "uncommitted changes"
	BlockedDiverged    = "commits the recorded tip lacks"
)

func (b *WorktreeBlocked) Error() string {
	return fmt.Sprintf("worktree %s does not contain the recorded tip %s and holds %s (%s), so it is left exactly as it is; %s",
		b.Path, short(b.Recorded), b.Cause, strings.Join(b.Paths, ", "), b.Recovery)
}

func CheckWorktree(checkout, root, item, recorded string) (*WorktreeBlocked, error) {
	branch := StoryBranch(item)
	path := filepath.Join(root, item)
	if recorded == "" {
		return nil, nil
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return nil, nil
	}
	top, err := TopLevel(path)
	if err != nil || top != physical(path) || Branch(top) != branch {
		return nil, nil
	}
	common, err := CommonDir(checkout)
	if err != nil {
		return nil, fmt.Errorf("member checkout %s: %w", checkout, err)
	}
	if c, err := CommonDir(top); err != nil || c != common {
		return nil, nil
	}
	if !HasCommit(top, recorded) {
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
		if !HasCommit(top, recorded) {
			return nil, nil
		}
	}
	if ok, err := IsAncestor(top, recorded, "HEAD"); err != nil || ok {
		return nil, err
	}
	return blockedBy(checkout, top, item, branch, recorded)
}

func blockedBy(checkout, top, item, branch, recorded string) (*WorktreeBlocked, error) {
	blocked := &WorktreeBlocked{Path: top, Recorded: recorded,
		Recovery: fmt.Sprintf("to keep it and reopen, run: git -C %s worktree move %s %s && git -C %s branch -m %s %s; then open the story again (a fresh worktree starts at the recorded tip)",
			checkout, top, freePath(top+"-stale"), freePath(top+"-stale"), branch, freeBranch(checkout, "stale/"+item))}
	changes, err := Status(top, nil)
	if err != nil {
		return nil, err
	}
	if len(changes) > 0 {
		blocked.Cause = BlockedUncommitted
		for _, c := range changes {
			blocked.Paths = append(blocked.Paths, c.Path)
		}
		return blocked, nil
	}
	behind, err := IsAncestor(top, "HEAD", recorded)
	if err != nil {
		return nil, err
	}
	if !behind {
		blocked.Cause = BlockedDiverged
		names, err := Raw(top, nil, "log", "--format=", "--name-only", "-z", recorded+"..HEAD")
		if err != nil {
			return nil, err
		}
		paths := strings.FieldsFunc(string(names), func(r rune) bool { return r == 0 })
		slices.Sort(paths)
		blocked.Paths = slices.Compact(paths)
		return blocked, nil
	}
	return nil, nil
}

func fastForward(checkout, top, item, branch, recorded string) error {
	blocked, err := blockedBy(checkout, top, item, branch, recorded)
	if err != nil {
		return err
	}
	if blocked != nil {
		return blocked
	}
	if _, err := Run(top, "merge", "--quiet", "--ff-only", recorded); err != nil {
		return fmt.Errorf("worktree %s cannot be fast-forwarded to the recorded tip %s of %s: %w", top, short(recorded), branch, err)
	}
	return nil
}

// freeBranch is name, or name-2, name-3, ...: the first that is no branch
// in dir's repository.
func freeBranch(dir, name string) string {
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s-%d", name, i)
		}
		if !HasCommit(dir, "refs/heads/"+n) {
			return n
		}
	}
}

// freePath is p, or p-2, p-3, ...: the first that does not exist.
func freePath(p string) string {
	for i := 1; ; i++ {
		n := p
		if i > 1 {
			n = fmt.Sprintf("%s-%d", p, i)
		}
		if _, err := os.Lstat(n); errors.Is(err, os.ErrNotExist) {
			return n
		}
	}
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

func MainTip(checkout, main string) (string, error) {
	ref := main
	if _, err := Run(checkout, "remote", "get-url", "origin"); err == nil {
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":refs/remotes/origin/"+main)
		if HasCommit(checkout, "refs/remotes/origin/"+main) {
			ref = "refs/remotes/origin/" + main
		}
	}
	tip, err := Commit(checkout, ref)
	if err != nil {
		return "", fmt.Errorf("member checkout %s has no branch %s: %w", checkout, main, err)
	}
	return tip, nil
}
