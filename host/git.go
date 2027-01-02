package host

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

type tree struct {
	dir     string
	gitDir  string
	ceiling string
	index   string
	env     []string
	holds   *os.File
	own     bool
}

func (t tree) git(ctx context.Context, args ...string) (string, error) {
	return t.feed(ctx, "", args...)
}

func (t tree) feed(ctx context.Context, stdin string, args ...string) (string, error) {
	full := []string{"-C", t.dir, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false", "-c", "core.fsmonitor=false"}
	if t.gitDir != "" {
		full = append(full, "--git-dir="+t.gitDir, "--work-tree="+t.dir)
	}
	if err := ctx.Err(); err != nil {
		return "", gitFault(fmt.Sprintf("git %s in %s: %s", args[0], t.dir, err))
	}
	if !t.own && slices.Contains([]string{"fetch", "push", "ls-remote"}, args[0]) {
		if err := changedAt(ctx, t.dir); err != nil {
			return "", err
		}
	}
	whole, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(finishes, kill) })()
	cmd := exec.CommandContext(whole, "git", append(full, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "GIT_DIR=") || strings.HasPrefix(e, "GIT_WORK_TREE=") || strings.HasPrefix(e, "GIT_INDEX_FILE=")
	})
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES="+t.ceiling)
	if t.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+t.index)
	}
	cmd.Env = append(cmd.Env, t.env...)
	if _, token := givenToken(); token != "" || fromServer() {
		cmd.Env = ownHelper(cmd.Env)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if t.holds != nil {
		cmd.ExtraFiles = []*os.File{t.holds}
	}
	cmd.Stdin = strings.NewReader(stdin)
	var out, fault bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &fault
	if err := cmd.Run(); err != nil {
		return "", gitFault(fmt.Sprintf("git %s in %s: %s", args[0], t.dir, cmp.Or(strings.TrimSpace(fault.String()), err.Error())))
	}
	return out.String(), nil
}

func (t tree) line(ctx context.Context, args ...string) (string, error) {
	out, err := t.git(ctx, args...)
	return strings.TrimSpace(out), err
}

func (t tree) commit(ctx context.Context, name string) string {
	id, _ := t.line(ctx, "rev-parse", "--verify", "--quiet", name+"^{commit}")
	return id
}

func (t tree) differs(ctx context.Context, from, to string) (bool, error) {
	changed, err := t.git(ctx, "diff", "--name-only", from, to, "--", folder)
	return changed != "", err
}

func (t tree) ref(ctx context.Context, name string) string {
	id, _ := t.line(ctx, "rev-parse", "--verify", "--quiet", name)
	return id
}

func (t tree) drop(ctx context.Context, under string) error {
	gone, err := t.git(ctx, "for-each-ref", "--format=delete %(refname)", under)
	if err != nil {
		return err
	}
	_, err = t.feed(ctx, gone, "update-ref", "--stdin")
	return err
}

func (t tree) shared(ctx context.Context) (string, error) {
	return t.line(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

func (t tree) export(ctx context.Context, what, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	gitDir, err := t.line(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	out := tree{dir: to, gitDir: gitDir, index: to + ".index"}
	defer os.Remove(out.index)
	if _, err := out.git(ctx, "read-tree", what); err != nil {
		return err
	}
	_, err = out.git(ctx, "checkout-index", "--all", "--force")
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
	t, name := tree{dir: filepath.Dir(real)}, filepath.Base(real)
	ignored, err := t.git(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--", name)
	if err != nil || ignored == "" {
		return nil, err
	}
	said, err := t.feed(ctx, name+"\x00", "check-ignore", "-v", "-z", "--stdin")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(said, "\x00")
	if len(parts) < 4 {
		return nil, gitFault(fmt.Sprintf("git check-ignore in %s says %q", t.dir, said))
	}
	by := Ignoring{File: parts[0], Line: parts[1], Text: parts[2]}
	if !filepath.IsAbs(by.File) {
		top, err := t.line(ctx, "rev-parse", "--show-toplevel")
		if err != nil {
			return nil, err
		}
		by.File = filepath.Join(top, by.File)
	}
	return &by, nil
}

func names(list string) []string {
	return slices.DeleteFunc(strings.Split(list, "\x00"), func(n string) bool { return n == "" })
}
