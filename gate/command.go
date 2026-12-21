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
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Command prepares a cancellable gate process. Call Finish after Run.
// Don't inherit an index or worktree from a Git hook. Ignore replacement
// objects: a local refs/replace must not substitute another commit's tree.
func Command(ctx context.Context, dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	env := cmd.Environ()
	for _, v := range env {
		if (!strings.HasPrefix(v, "GIT_") || gitx.ConfigEntry(v)) && !strings.HasPrefix(v, "SATELLE_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1")
	cmd.WaitDelay = time.Second
	commandGroup(cmd)
	return cmd
}

// Start starts a gate process (one Command prepared, or another started
// in a process group of its own) and lowers it and its children below
// satelle serve: nice GateNice and the lowest best-effort IO level on Linux, unchanged
// elsewhere. Serve's own priority is untouched.
func Start(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	lower(cmd.Process.Pid)
	return nil
}

// RunLowered is cmd.Run for a gate process: Start, then Wait.
func RunLowered(cmd *exec.Cmd) error {
	if err := Start(cmd); err != nil {
		return err
	}
	return cmd.Wait()
}

// Finish stops any remaining children of a gate process.
func Finish(cmd *exec.Cmd) {
	if cmd.Process != nil {
		finishGroup(cmd)
	}
}

// Diff returns the committed patch, without external helpers or local replacements.
func Diff(ctx context.Context, repo, from, to string) ([]byte, error) {
	if !commitID.MatchString(from) || !commitID.MatchString(to) {
		return nil, errors.New("expected full base and revision IDs")
	}
	return git(ctx, repo, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", from+".."+to, "--")
}

// VerifyReadOnly catches a reviewer that changed HEAD or the checkout
// despite the read-only permissions. A changed tree cannot supply a vote.
func VerifyReadOnly(ctx context.Context, dir, revision string) error {
	head, err := git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(head)) != revision {
		return errors.New("review checkout changed revision")
	}
	status, err := git(ctx, dir, "--no-optional-locks", "status", "--porcelain", "--ignored")
	if err != nil {
		return err
	}
	if len(status) != 0 {
		return errors.New("reviewer changed read-only checkout")
	}
	return nil
}

func git(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := Command(ctx, repo, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.sparseCheckout=false"}, args...)...)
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
// worktreeLocks serialises the worktree administration (prune, add,
// remove) of detached checks on one repository within this process:
// concurrent checks or reviews on one repository (such as a station's
// review gates run at once) would otherwise see each other's half-removed
// worktrees as prunable and fail to add or remove their own.
var worktreeLocks sync.Map // cleaned repository path -> *sync.Mutex

func worktreeAdmin(repo string, do func() error) error {
	key := filepath.Clean(repo)
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	mu, _ := worktreeLocks.LoadOrStore(key, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	return do()
}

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
		if filepath.Dir(parent) != tempRoot || !strings.HasPrefix(filepath.Base(parent), ScratchPrefix) || filepath.Base(dir) != "tree" {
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

func (c check) detached(ctx context.Context, control, repo string, r *factory.CheckResult) (out []byte) {
	// A command or rerun command naming {scripts} or SATELLE_SCRIPTS runs the applied policy
	// revision's .satelle/scripts, read from the control repository's
	// objects: the member checkout need not have .satelle/ at all.
	var scripts *policy.Scripts
	if policy.UsesScripts(c.command) || policy.UsesScripts(c.rerunCommand) {
		var err error
		scripts, err = policy.MaterialiseScripts(control, r.Policy)
		if err != nil {
			return unavailable(r, "launch", fmt.Errorf("check not run: %w", err))
		}
		defer scripts.Remove()
	}
	c.repo = repo
	err := Detached(ctx, repo, Tree(*r), func(dir string) error {
		env, err := recordsEnv(ctx, filepath.Dir(dir), CheckEnv(control, r))
		if err != nil {
			return err
		}
		out = c.runCommand(ctx, dir, filepath.Dir(dir), scripts, r, env)
		return nil
	})
	if err != nil {
		out = append(out, unavailable(r, "launch", err)...)
	}
	return out
}

// Detached provides a fresh, verified checkout for exactly one gate attempt.
func Detached(ctx context.Context, repo, revision string, run func(string) error) (err error) {
	if !commitID.MatchString(revision) {
		return errors.New("expected full revision ID")
	}
	tmp, err := os.MkdirTemp(ScratchRoot(), ScratchPrefix)
	if err != nil {
		return err
	}
	defer RemoveScratch(tmp)
	lock, err := holdScratch(tmp)
	if err != nil {
		return err
	}
	defer lock.Close()
	dir := filepath.Join(tmp, "tree")
	if err := worktreeAdmin(repo, func() error {
		if err := pruneChecks(ctx, repo, filepath.Dir(tmp)); err != nil {
			return err
		}
		_, err := git(ctx, repo, "worktree", "add", "--quiet", "--detach", dir, revision)
		return err
	}); err != nil {
		return err
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err = errors.Join(err, worktreeAdmin(repo, func() error {
			_, err := git(clean, repo, "worktree", "remove", "--force", dir)
			return err
		}))
	}()
	head, err := git(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(head)) != revision {
		return errors.New("unexpected detached HEAD")
	}
	return run(dir)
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

func CheckEnv(control string, r *factory.CheckResult) []string {
	var env []string
	if control != "" {
		env = append(env, "SATELLE_CONTROL="+control)
	}
	if r.Policy != "" {
		env = append(env, "SATELLE_POLICY="+r.Policy)
	}
	if r.Base != "" {
		env = append(env, "SATELLE_BASE="+r.Base)
	}
	if exe, err := os.Executable(); err == nil {
		env = append(env, "SATELLE_DRIVER_BIN="+strings.TrimSuffix(exe, " (deleted)"))
	}
	return env
}

func (c check) runCommand(parent context.Context, dir, scratch string, scripts *policy.Scripts, r *factory.CheckResult, env []string) []byte {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	cmd := Command(ctx, dir, "sh", "-c", scripts.Expand(c.command))
	cmd.Env = append(cmd.Env, env...)
	cmd.Env = append(cmd.Env, c.skipEnv(dir)...)
	if scratch != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+scratch)
	}
	if scripts != nil {
		cmd.Env = append(cmd.Env, scripts.Env())
	}
	var output capture
	cmd.Stdout, cmd.Stderr = &output, &output
	sample := samplePressure(parent, min(max(c.timeout/20, 10*time.Millisecond), 15*time.Second))
	err := RunLowered(cmd)
	Finish(cmd)
	over := sample.stop()
	key := r.Gate + "@" + r.Revision
	r.Truncated = output.truncated
	switch {
	case parent.Err() != nil:
		r.Result, r.Cause, r.Exit = "wait", "launch", -1
	case ctx.Err() != nil:
		// A gate runs below serve's priority: on a host over its pressure
		// limit for most of the run a timeout says the host was busy, not
		// that the tree is slow, up to MaxPressureWaits times a revision.
		if over != "" {
			if n, ok := pressureWaited(key); ok {
				r.Result, r.Cause, r.Exit = "wait", CausePressure, -1
				fmt.Fprintf(&output, "\nsatelle: check exceeded %s while %s (pressure wait %d of %d); it runs again\n", c.timeout, over, n, MaxPressureWaits)
				break
			}
			reject(r, -1, "timeout", fmt.Sprintf("check exceeded %s on %d runs of this revision, each while %s", c.timeout, MaxPressureWaits+1, over))
			r.Cause = "timeout"
			break
		}
		pressureCleared(key)
		reject(r, -1, "timeout", "check exceeded "+c.timeout.String())
		r.Cause = "timeout"
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		// WaitDelay can close pipes inherited by a child after the shell passed.
		pressureCleared(key)
		r.Result = "pass"
	case cmd.ProcessState == nil || cmd.ProcessState.Success():
		return unavailable(r, "launch", err)
	default:
		pressureCleared(key)
		declared := classifyExit(r, cmd.ProcessState.ExitCode(), output.data.String())
		rep := parseTests(output.data.String())
		testFindings(r, rep, declared)
		if declared == 0 && rep.rerunnable() && (c.rerunCommand != "" || slices.ContainsFunc(rep.Tests, func(t failedTest) bool { _, held := c.quarantinedAs(t); return held })) {
			c.rerun(parent, dir, scratch, scripts, r, rep, declared, &output)
			r.Truncated = output.truncated
		}
	}
	return output.data.Bytes()
}

// The tree controls both the exit status and the output. It may supply
// findings, but only the host can identify an infrastructure wait.
func classifyExit(r *factory.CheckResult, exit int, output string) int {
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
	declared := len(r.Findings)
	if exit < 0 {
		reject(r, exit, "signal", "check terminated by signal")
		return declared
	}
	reject(r, exit, fmt.Sprintf("exit-%d", exit), fmt.Sprintf("check exited %d", exit))
	return declared
}
