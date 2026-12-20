// Package gitx runs the Git operations Satelle composes: story worktrees and
// branches, status, staged paths, remote tips and pushes with a lease. It
// shells out to git and keeps no state; callers decide what a result means.
package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// Error is a failed git command with its stderr.
type Error struct {
	Args   []string
	Err    error
	Stderr string
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("git %s: %s", strings.Join(e.Args, " "), msg)
}

func (e *Error) Unwrap() error { return e.Err }

// Run runs git in dir and returns its stdout with surrounding space trimmed.
// The environment is the caller's, minus variables that would point git at
// another repository.
func Run(dir string, args ...string) (string, error) {
	out, err := Raw(dir, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// Raw runs git in dir with extra environment entries and returns stdout as is.
func Raw(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(cleanEnv(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), &Error{Args: args, Err: err, Stderr: stderr.String()}
	}
	return stdout.Bytes(), nil
}

// cleanEnv drops GIT_DIR and friends: a hook or a test run inside another
// git command must not redirect Satelle's git calls.
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_PREFIX":
			continue
		}
		out = append(out, kv)
	}
	return out
}

func ConfigEntry(kv string) bool {
	name, _, _ := strings.Cut(kv, "=")
	if name == "GIT_CONFIG_COUNT" {
		return true
	}
	for _, prefix := range []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"} {
		if n, ok := strings.CutPrefix(name, prefix); ok && n != "" && strings.Trim(n, "0123456789") == "" {
			return true
		}
	}
	return false
}

// Commit resolves rev to a full commit ID.
func Commit(dir, rev string) (string, error) {
	return Run(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
}

// HasCommit reports whether the object rev names is a commit in dir's repository.
func HasCommit(dir, rev string) bool {
	_, err := Commit(dir, rev)
	return err == nil
}

// TopLevel returns the physical top-level directory of the work tree holding dir.
func TopLevel(dir string) (string, error) {
	top, err := Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return physical(top), nil
}

// GitDir returns the absolute git directory of dir's work tree: for a linked
// worktree, its private directory under the main repository's .git/worktrees.
func GitDir(dir string) (string, error) {
	d, err := Run(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	return physical(d), nil
}

// CommonDir returns the absolute git directory shared by all worktrees of dir's repository.
func CommonDir(dir string) (string, error) {
	d, err := Run(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return physical(d), nil
}

// Branch returns the branch checked out in dir ("" when detached).
func Branch(dir string) string {
	b, err := Run(dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return b
}

func physical(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

// Change is one entry of git status --porcelain: its two-letter status (XY,
// "??" untracked, "!!" ignored) and its path relative to the work tree.
type Change struct {
	XY, Path string
}

// Status lists the changes in dir's work tree, untracked files one by one.
// extra arguments go before "--" (for example "--ignored=matching");
// paths, when given, limit the listing.
func Status(dir string, extra []string, paths ...string) ([]Change, error) {
	args := append([]string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}, extra...)
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	out, err := Raw(dir, nil, args...)
	if err != nil {
		return nil, err
	}
	return parseStatus(out), nil
}

// parseStatus reads porcelain v1 -z output: "XY path" entries separated by
// NUL; a rename or copy is followed by its source path, which is skipped.
func parseStatus(out []byte) []Change {
	var changes []Change
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		c := Change{XY: f[:2], Path: f[3:]}
		changes = append(changes, c)
		if c.XY[0] == 'R' || c.XY[0] == 'C' {
			i++ // the source path of a rename or copy
		}
	}
	return changes
}

// Staged lists the paths staged for the next commit in dir (added, changed,
// renamed or deleted), relative to the work tree.
func Staged(dir string) ([]string, error) {
	out, err := Raw(dir, nil, "diff", "--cached", "--name-only", "-z", "--no-renames")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// ErrNoRemote reports a work tree without the named remote.
var ErrNoRemote = errors.New("no such remote")

// RemoteTip returns the commit the remote's branch points at, "" when the
// remote has no such branch.
func RemoteTip(dir, remote, branch string) (string, error) {
	if _, err := Run(dir, "remote", "get-url", remote); err != nil {
		return "", fmt.Errorf("%w %q in %s", ErrNoRemote, remote, dir)
	}
	out, err := Run(dir, "ls-remote", "--exit-code", remote, "refs/heads/"+branch)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) {
			if exit, ok := ge.Err.(*exec.ExitError); ok && exit.ExitCode() == 2 {
				return "", nil // no matching ref
			}
		}
		return "", err
	}
	sha, _, _ := strings.Cut(out, "\t")
	return strings.TrimSpace(sha), nil
}

// PushWithLease pushes the local commit to as remote branch, only if the
// remote branch is at from ("" means: only if it does not exist yet). It
// never pushes anything but that one branch: no tags follow it, whatever
// push.followTags says (SPEC 8.3).
func PushWithLease(dir, remote, branch, from, to string) error {
	_, err := Run(dir, "push", "--porcelain", "--no-follow-tags", "--force-with-lease=refs/heads/"+branch+":"+from, remote, to+":refs/heads/"+branch)
	return err
}

var fetches atomic.Uint64

// Fetch fetches one branch of a remote and returns the commit it fetched.
// It never reads the shared FETCH_HEAD, which any concurrent fetch in the
// same repository (another worktree, a driver session, a land command)
// overwrites: the branch is fetched into a ref of this call's own, read
// from there and the ref deleted.
func Fetch(dir, remote, branch string) (string, error) {
	own := fmt.Sprintf("refs/satelle/fetch/%d-%d-%d", os.Getpid(), time.Now().UnixNano(), fetches.Add(1))
	defer func() { _, _ = Run(dir, "update-ref", "-d", own) }()
	if _, err := Run(dir, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote, "+refs/heads/"+branch+":"+own); err != nil {
		return "", err
	}
	return Commit(dir, own)
}

func MergeConflicts(dir, ours, theirs string) ([]string, error) {
	_, paths, err := MergeTree(dir, ours, theirs)
	return paths, err
}

func MergeTree(dir, ours, theirs string) (string, []string, error) {
	out, err := Raw(dir, nil, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	var ge *Error
	if err != nil && !(errors.As(err, &ge) && exitCode(ge.Err) == 1) {
		return "", nil, err
	}
	fields := strings.Split(string(out), "\x00")
	var paths []string
	for _, p := range fields[1:] {
		if p != "" {
			paths = append(paths, p)
		}
	}
	if err != nil && len(paths) == 0 {
		return "", nil, err
	}
	return strings.TrimSpace(fields[0]), paths, nil
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
