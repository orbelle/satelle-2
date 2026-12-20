package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type Checkout struct {
	Path, Revision string
}

func CheckoutPath(root, item string) string { return filepath.Join(root, item+"-read") }

func EnsureCheckout(checkout, root, item, main string) (Checkout, error) {
	path := CheckoutPath(root, item)
	c := Checkout{Path: path}
	common, err := CommonDir(checkout)
	if err != nil {
		return c, fmt.Errorf("member checkout %s: %w", checkout, err)
	}
	mainRef := main
	if _, err := Run(checkout, "remote", "get-url", "origin"); err == nil {
		_, _ = Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":refs/remotes/origin/"+main)
		if HasCommit(checkout, "refs/remotes/origin/"+main) {
			mainRef = "refs/remotes/origin/" + main
		}
	}
	if !HasCommit(checkout, mainRef) {
		return c, fmt.Errorf("member checkout %s has no branch %s to read", checkout, main)
	}
	sha, err := Commit(checkout, mainRef)
	if err != nil {
		return c, err
	}
	info, statErr := os.Stat(path)
	switch {
	case statErr == nil:
		if !info.IsDir() {
			return c, fmt.Errorf("%s exists and is not a directory", path)
		}
		top, err := TopLevel(path)
		if err != nil || top != physical(path) {
			return c, fmt.Errorf("%s exists but is not a git worktree; move it aside", path)
		}
		if cd, err := CommonDir(top); err != nil || cd != common {
			return c, fmt.Errorf("%s is a worktree of another repository (%s), not of %s; move it aside", path, cd, checkout)
		}
		if b := Branch(top); b != "" {
			return c, fmt.Errorf("%s is on branch %s, not a detached checkout of %s; move it aside", path, b, main)
		}
		if _, err := Run(top, "checkout", "--quiet", "--force", "--detach", sha); err != nil {
			return c, err
		}
		if _, err := Run(top, "clean", "-ffdxq"); err != nil {
			return c, err
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := os.MkdirAll(root, 0o755); err != nil {
			return c, err
		}
		if _, err := Run(checkout, "worktree", "add", "--quiet", "--detach", path, sha); err != nil {
			return c, err
		}
	default:
		return c, statErr
	}
	top, err := TopLevel(path)
	if err != nil {
		return c, err
	}
	c.Path, c.Revision = top, sha
	return c, nil
}
