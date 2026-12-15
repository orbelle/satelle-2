package judge

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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
	Contract string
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
	if len(s.Launch) == 0 {
		return errors.New("missing Claude launch argv")
	}
	args := []string{s.Launch[0], "--setting-sources", "user", "--settings", "{settings}"}
	for rest := s.Launch[1:]; len(rest) > 0; rest = rest[1:] {
		switch {
		case len(rest) > 1 && rest[0] == "--settings" && rest[1] == "{settings}":
			rest = rest[1:]
		case rest[0] == "--settings={settings}":
		case rest[0] == "--settings", strings.HasPrefix(rest[0], "--settings="),
			rest[0] == "--setting-sources", strings.HasPrefix(rest[0], "--setting-sources="):
			return errors.New("Satelle supplies Claude review settings and setting sources")
		default:
			args = append(args, rest[0])
		}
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
	// A prompt too large for one argument goes to a file, and {prompt} gets
	// a pointer to it; the recorded prompt stays the full one.
	inline, path := s.Prompt, ""
	if file, pointer := kernel.PromptPlan(s.Launch, s.Prompt); file {
		var err error
		if path, err = WritePrompt(s.PromptDir, s.Prompt); err != nil {
			return nil, -1, err
		}
		defer os.Remove(path)
		if pointer {
			inline = kernel.PromptPointer(path, len(s.Prompt), s.Contract)
		}
	}
	expand := strings.NewReplacer("{prompt}", inline, kernel.PromptFilePlaceholder, path, "{session}", s.Name, "{settings}", s.Settings)
	var args []string
	for _, arg := range s.Launch[1:] {
		args = append(args, expand.Replace(arg))
	}
	cmd := gate.Command(ctx, s.Dir, s.Launch[0], args...)
	env := cmd.Env
	cmd.Env = nil
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key != "CLAUDECODE" && key != "CLAUDE_PROJECT_DIR" && !strings.HasSuffix(key, "_SESSION_ID") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "SATELLE_SESSION="+s.Name, "SATELLE_AGENT="+s.Agent)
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
