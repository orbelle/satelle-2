package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Don't inherit an index or worktree from a Git hook. Ignore replacement
// objects: a local refs/replace must not substitute another commit's tree.
func command(ctx context.Context, dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	env := cmd.Environ()
	for _, v := range env {
		if !strings.HasPrefix(v, "GIT_") && !strings.HasPrefix(v, "SATELLE_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1")
	cmd.WaitDelay = time.Second
	commandGroup(cmd)
	return cmd
}

func git(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := command(ctx, repo, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.sparseCheckout=false"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// A crash followed by temp cleanup can leave a registration behind. A blanket
// worktree prune could also forget worktrees on unmounted volumes.
func pruneChecks(ctx context.Context, repo, tempRoot string) error {
	// Git records canonical paths even when the system temp root is a symlink.
	tempRoot, err := filepath.EvalSymlinks(tempRoot)
	if err != nil {
		return err
	}
	list, err := git(ctx, repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(string(list), "\x00\x00") {
		if !strings.Contains(entry, "\x00prunable ") || !strings.Contains(entry, "\x00detached\x00") {
			continue
		}
		line, _, _ := strings.Cut(entry, "\x00")
		dir := filepath.FromSlash(strings.TrimPrefix(line, "worktree "))
		parent := filepath.Dir(dir)
		if filepath.Dir(parent) != tempRoot || !strings.HasPrefix(filepath.Base(parent), "satelle-check-") || filepath.Base(dir) != "tree" {
			continue
		}
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			if _, err := git(ctx, repo, "worktree", "remove", dir); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c check) detached(ctx context.Context, repo string, r *factory.CheckResult) (out []byte) {
	tmp, err := os.MkdirTemp("", "satelle-check-")
	if err != nil {
		return unavailable(r, "launch", err)
	}
	defer os.RemoveAll(tmp)
	if err := pruneChecks(ctx, repo, filepath.Dir(tmp)); err != nil {
		return unavailable(r, "launch", err)
	}
	dir := filepath.Join(tmp, "tree")
	if _, err := git(ctx, repo, "worktree", "add", "--quiet", "--detach", dir, r.Revision); err != nil {
		return unavailable(r, "launch", err)
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := git(clean, repo, "worktree", "remove", "--force", dir); err != nil {
			out = append(out, '\n')
			out = append(out, unavailable(r, "launch", err)...)
		}
	}()
	head, err := git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return unavailable(r, "launch", err)
	}
	if strings.TrimSpace(string(head)) != r.Revision {
		return unavailable(r, "launch", errors.New("unexpected detached HEAD"))
	}
	return c.runCommand(ctx, dir, r)
}

// Keep draining both pipes even for very noisy commands. Match the default
// maximum blob size (appendix D) and flag any truncation in the result.
type capture struct {
	data      bytes.Buffer
	truncated bool
}

func (b *capture) Write(p []byte) (int, error) {
	n := min(len(p), (16<<20)-b.data.Len())
	b.truncated = b.truncated || n < len(p)
	b.data.Write(p[:n])
	return len(p), nil
}

func (c check) runCommand(parent context.Context, dir string, r *factory.CheckResult) []byte {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	cmd := command(ctx, dir, "sh", "-c", c.command)
	var output capture
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if cmd.Process != nil {
		finishGroup(cmd)
	}
	r.Truncated = output.truncated
	switch {
	case parent.Err() != nil:
		r.Result, r.Cause, r.Exit = "wait", "launch", -1
	case ctx.Err() != nil:
		reject(r, -1, "timeout", "check exceeded "+c.timeout.String())
		r.Cause = "timeout"
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		// WaitDelay can close pipes inherited by a child after the shell passed.
		r.Result = "pass"
	case cmd.ProcessState == nil || cmd.ProcessState.Success():
		return unavailable(r, "launch", err)
	default:
		classifyExit(r, cmd.ProcessState.ExitCode(), output.data.String())
	}
	return output.data.Bytes()
}

// The tree controls both the exit status and the output. It may supply
// findings, but only the host can identify an infrastructure wait.
func classifyExit(r *factory.CheckResult, exit int, output string) {
	for line := range strings.SplitSeq(output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "SATELLE-FINDING ")
		if !ok {
			continue
		}
		id, text, _ := strings.Cut(rest, " ")
		// An optional token of criteria, such as AC2 or AC1,AC3, cites what
		// the finding concerns: SATELLE-FINDING <id> [AC<n>[,AC<n>]] <text>.
		var cited []string
		if first, after, ok := strings.Cut(text, " "); ok && after != "" {
			ids := strings.Split(first, ",")
			if !slices.ContainsFunc(ids, func(s string) bool { return !kernel.IsCriterionID(s) }) {
				cited, text = ids, after
			}
		}
		if id != "" && text != "" {
			r.Findings = append(r.Findings, factory.Finding{ID: id, Text: text, Criteria: cited})
		}
	}
	if exit < 0 {
		reject(r, exit, "signal", "check terminated by signal")
		return
	}
	reject(r, exit, fmt.Sprintf("exit-%d", exit), fmt.Sprintf("check exited %d", exit))
}
