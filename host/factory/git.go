package factory

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const finishes = 5 * time.Second

type Tree struct {
	Dir     string
	GitDir  string
	Ceiling string
	Index   string
	Env     []string
	Holds   *os.File
}

func (t Tree) Git(ctx context.Context, args ...string) (string, error) {
	return t.Feed(ctx, "", args...)
}

func (t Tree) Feed(ctx context.Context, stdin string, args ...string) (string, error) {
	full := []string{"-C", t.Dir, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false", "-c", "core.fsmonitor=false"}
	if t.GitDir != "" {
		full = append(full, "--git-dir="+t.GitDir, "--work-tree="+t.Dir)
	}
	if err := ctx.Err(); err != nil {
		return "", GitFault(fmt.Sprintf("git %s in %s: %s", args[0], t.Dir, err))
	}
	whole, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(finishes, kill) })()
	cmd := exec.CommandContext(whole, "git", append(full, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "GIT_DIR=") || strings.HasPrefix(e, "GIT_WORK_TREE=") || strings.HasPrefix(e, "GIT_INDEX_FILE=")
	})
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES="+t.Ceiling)
	if t.Index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+t.Index)
	}
	cmd.Env = append(cmd.Env, t.Env...)
	if _, token := givenToken(); token != "" || fromServer() {
		cmd.Env = OwnHelper(cmd.Env)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if t.Holds != nil {
		cmd.ExtraFiles = []*os.File{t.Holds}
	}
	cmd.Stdin = strings.NewReader(stdin)
	var out, fault bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &fault
	if err := cmd.Run(); err != nil {
		return "", GitFault(fmt.Sprintf("git %s in %s: %s", args[0], t.Dir, cmp.Or(strings.TrimSpace(fault.String()), err.Error())))
	}
	return out.String(), nil
}

func (t Tree) Line(ctx context.Context, args ...string) (string, error) {
	out, err := t.Git(ctx, args...)
	return strings.TrimSpace(out), err
}

func (t Tree) Commit(ctx context.Context, name string) string {
	id, _ := t.Line(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	return id
}

func (t Tree) differs(ctx context.Context, from, to string) (bool, error) {
	changed, err := t.Git(ctx, "diff", "--name-only", from, to, "--", Folder)
	return changed != "", err
}

func (t Tree) Ref(ctx context.Context, name string) string {
	id, _ := t.Line(ctx, "rev-parse", "--verify", "--quiet", name)
	return id
}

func (t Tree) Drop(ctx context.Context, under string) error {
	gone, err := t.Git(ctx, "for-each-ref", "--format=delete %(refname)", under)
	if err != nil {
		return err
	}
	_, err = t.Feed(ctx, gone, "update-ref", "--stdin")
	return err
}

func (t Tree) Shared(ctx context.Context) (string, error) {
	return t.Line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

func (t Tree) Export(ctx context.Context, what, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	gitDir, err := t.Line(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	out := Tree{Dir: to, GitDir: gitDir, Index: to + ".index"}
	defer os.Remove(out.Index)
	if _, err := out.Git(ctx, "read-tree", what); err != nil {
		return err
	}
	_, err = out.Git(ctx, "checkout-index", "--all", "--force")
	return err
}

type Ignoring struct {
	File, Line, Text string
}

func ignoredBy(ctx context.Context, path string) (*Ignoring, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	t, name := Tree{Dir: filepath.Dir(real)}, filepath.Base(real)
	ignored, err := t.Git(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--", name)
	if err != nil || ignored == "" {
		return nil, err
	}
	said, err := t.Feed(ctx, name+"\x00", "check-ignore", "-v", "-z", "--stdin")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(said, "\x00")
	if len(parts) < 4 {
		return nil, GitFault(fmt.Sprintf("git check-ignore in %s says %q", t.Dir, said))
	}
	by := Ignoring{File: parts[0], Line: parts[1], Text: parts[2]}
	if !filepath.IsAbs(by.File) {
		top, err := t.Line(ctx, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		by.File = filepath.Join(top, by.File)
	}
	return &by, nil
}

func Names(list string) []string {
	return slices.DeleteFunc(strings.Split(list, "\x00"), func(n string) bool { return n == "" })
}
