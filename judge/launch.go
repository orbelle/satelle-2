package judge

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

// Launcher starts a fresh session, waits for it and returns its stdout.
// Exit 75 denotes quota. Never read verdicts from the filesystem.
type Launcher interface {
	Launch(context.Context, Session) (output []byte, exit int, err error)
}

type Session struct {
	Name, Agent, Dir, Prompt, Settings string
	Launch                             []string
	// PromptDir is where a prompt file is written (a private directory;
	// empty is the system temporary directory) when the launch names
	// {prompt_file} or its {prompt} would exceed kernel.MaxInlinePrompt.
	// The file is removed when the session ends.
	PromptDir string
	// Contract restates the output the full prompt asks for, in the
	// pointer prompt that replaces an oversized {prompt}.
	Contract    string
	MaxArgBytes int
}

type Delivery struct {
	Inline, File string
	NeedFile     bool
	Pointer      bool
	Note         string
	Exec         int
	Refused      string
}

func (s Session) argLimit() int {
	if s.MaxArgBytes > 0 {
		return s.MaxArgBytes
	}
	return kernel.HostMaxArgBytes(runtime.GOOS).Bytes
}

func (s Session) args(d Delivery) []string {
	file := ""
	if d.NeedFile {
		file = d.File
	}
	expand := strings.NewReplacer("{prompt}", d.Inline, kernel.PromptFilePlaceholder, file, "{session}", s.Name, "{settings}", s.Settings)
	var args []string
	for _, arg := range s.Launch[1:] {
		args = append(args, expand.Replace(arg))
	}
	return args
}

func (s Session) Plan(path string, env []string) Delivery {
	d := Delivery{Inline: s.Prompt, File: path}
	limit := s.argLimit()
	d.NeedFile, d.Pointer = kernel.PromptPlan(s.Launch, s.Prompt, limit)
	if d.Pointer {
		d.Inline = kernel.PromptPointer(path, len(s.Prompt), s.Contract)
		d.Note = kernel.PromptByFile(kernel.PromptArgBytes(s.Launch, s.Prompt), limit)
	}
	measure := func() { d.Exec = kernel.ExecBytes(append([]string{s.Launch[0]}, s.args(d)...), env) }
	measure()
	argMax, known := kernel.HostArgMax()
	if !known || d.Exec <= argMax.Bytes {
		return d
	}
	if !d.Pointer && kernel.DeclaresPrompt(s.Launch) {
		d.NeedFile, d.Pointer = true, true
		d.Note = "prompt by file: " + kernel.OverArgMax(d.Exec, argMax)
		d.Inline = kernel.PromptPointer(path, len(s.Prompt), s.Contract)
		measure()
	}
	if d.Exec > argMax.Bytes {
		d.Refused = kernel.OverArgMax(d.Exec, argMax) + " with the prompt by file"
	}
	return d
}

func (s Session) env(ctx context.Context) []string {
	var env []string
	for _, entry := range gate.Command(ctx, s.Dir, s.Launch[0]).Env {
		key, _, _ := strings.Cut(entry, "=")
		if key != "CLAUDECODE" && key != "CLAUDE_PROJECT_DIR" && !strings.HasSuffix(key, "_SESSION_ID") {
			env = append(env, entry)
		}
	}
	return append(env, "SATELLE_SESSION="+s.Name, "SATELLE_AGENT="+s.Agent)
}

func (s Session) Measure(ctx context.Context) Delivery {
	if len(s.Launch) == 0 {
		return Delivery{}
	}
	return s.Plan(filepath.Join(cmp.Or(s.PromptDir, os.TempDir()), "satelle-prompt-000000000.md"), s.env(ctx))
}

// CauseExec is the wait cause of a reviewer that could not be executed for
// a reason retrying will not change (PermanentLaunch): the driver holds
// the item with the reason instead of retrying every sweep.
const CauseExec = "exec"

// PermanentLaunch reports whether a launch failed to exec for a reason a
// retry will not change: the argument list is too long, or the executable
// is not found, not executable or not a program.
func PermanentLaunch(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.E2BIG) || errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var pe *fs.PathError
	return errors.As(err, &pe) && pe.Op == "fork/exec" &&
		(errors.Is(pe.Err, syscall.ENOENT) || errors.Is(pe.Err, syscall.EACCES) || errors.Is(pe.Err, syscall.ENOEXEC))
}

// WritePrompt writes prompt to a new file in dir (the system temporary
// directory when empty), readable only by its owner, and returns its
// absolute path.
func WritePrompt(dir, prompt string) (string, error) {
	f, err := os.CreateTemp(dir, "satelle-prompt-*.md")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(prompt)
	if err = errors.Join(err, f.Chmod(0o600), f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return filepath.Abs(f.Name())
}

// --settings is additive: also disable project and local settings. Supply
// these options before any -- separator, allowing the A.1 placeholder.
func (s *Session) claudeSettings(settings string) error {
	args, err := kernel.ClaudeReviewLaunch(s.Launch)
	if err != nil {
		return err
	}
	s.Launch, s.Settings = args, settings
	return nil
}

type Headless struct{}

var errVerdictFile = errors.New("unsupported {verdict} placeholder: return the verdict on stdout only")

const maxOutput = 16 << 20

type capture struct {
	data     bytes.Buffer
	overflow bool
}

func (b *capture) Write(p []byte) (int, error) {
	n := min(len(p), maxOutput-b.data.Len())
	b.overflow = b.overflow || n < len(p)
	b.data.Write(p[:n])
	return len(p), nil
}

func (Headless) Launch(ctx context.Context, s Session) ([]byte, int, error) {
	if kernel.DeclaresVerdictFile(s.Launch) {
		return nil, -1, errVerdictFile
	}
	if len(s.Launch) == 0 || !filepath.IsAbs(s.Launch[0]) && strings.ContainsAny(s.Launch[0], `/\`) {
		return nil, -1, errors.New("use an installed reviewer or an absolute launcher path")
	}
	env := s.env(ctx)
	d := s.Measure(ctx)
	if d.NeedFile {
		path, err := WritePrompt(s.PromptDir, s.Prompt)
		if err != nil {
			return nil, -1, err
		}
		defer os.Remove(path)
		d = s.Plan(path, env)
	}
	if d.Refused != "" {
		return nil, -1, fmt.Errorf("%s: %w", d.Refused, syscall.E2BIG)
	}
	cmd := gate.Command(ctx, s.Dir, s.Launch[0], s.args(d)...)
	cmd.Env = env
	if !strings.Contains(strings.Join(s.Launch, "\n"), "{prompt}") && !kernel.DeclaresPromptFile(s.Launch) {
		cmd.Stdin = strings.NewReader(s.Prompt)
	}
	var stdout, stderr capture
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	gate.Finish(cmd)
	if err != nil {
		exit := -1
		if cmd.ProcessState != nil {
			exit = cmd.ProcessState.ExitCode()
		}
		if stdout.data.Len() == 0 {
			return stderr.data.Bytes(), exit, err
		}
		return stdout.data.Bytes(), exit, err
	}
	if stdout.overflow {
		return nil, 0, errors.New("verdict exceeds 16 MiB")
	}
	return stdout.data.Bytes(), 0, nil
}

var errUndeclaredVerdict = errors.New("tampering: undeclared verdict beside the review checkout")

func (runner Runner) launch(ctx context.Context, s Session) ([]byte, int, error) {
	stdout, exit, err := runner.Launcher.Launch(ctx, s)
	// Do not follow a link or turn tampering into a retry.
	if _, statErr := os.Lstat(filepath.Join(filepath.Dir(s.Dir), "verdict")); !os.IsNotExist(statErr) {
		return nil, exit, errUndeclaredVerdict
	}
	return stdout, exit, err
}

// This is a read-only working tree, not OS isolation (SPEC 9.4). Never
// follow a tracked symlink, including when restoring directories for Git.
func permissions(dir string, restore bool) error {
	return filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return err
		}
		if restore {
			if d.IsDir() {
				return os.Chmod(name, 0700)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(name, info.Mode().Perm()&^0222)
	})
}

// ProbeLaunch launches a reviewer's exact launch as a review attempt does
// (Headless: direct exec, the same environment filtering, the prompt by
// {prompt}, {prompt_file} or stdin as the template says), in dir, for
// satelle doctor --agents --live. A Claude reviewer gets the review
// settings as an attempt does. ctx bounds it.
func ProbeLaunch(ctx context.Context, name string, a kernel.Agent, session, dir, prompt, reviewSettings string) ([]byte, int, error) {
	s := Session{Name: session, Agent: name, Dir: dir, Launch: slices.Clone(a.Launch), Prompt: prompt,
		PromptDir: filepath.Dir(dir), Contract: "Print only the line the prompt asks for.", MaxArgBytes: a.ArgLimit().Bytes}
	if a.Harness == "claude" {
		if err := s.claudeSettings(reviewSettings); err != nil {
			return nil, -1, err
		}
	}
	return Headless{}.Launch(ctx, s)
}
