package judge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/gate"
)

// Launcher starts a fresh session, waits for it and returns stdout; exit 75
// denotes quota. Expand {verdict} only in argv, never in the environment.
// The runner owns channel selection, file reads and cleanup for every launcher.
type Launcher interface {
	Launch(context.Context, Session) (output []byte, exit int, err error)
}

type Session struct {
	Name, Agent, Dir, Prompt, Verdict, Settings string
	Launch                                      []string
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
	if len(s.Launch) == 0 || !filepath.IsAbs(s.Launch[0]) && strings.ContainsAny(s.Launch[0], `/\`) {
		return nil, -1, errors.New("use an installed reviewer or an absolute launcher path")
	}
	expand := strings.NewReplacer("{prompt}", s.Prompt, "{session}", s.Name, "{verdict}", s.Verdict, "{settings}", s.Settings)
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
	if !strings.Contains(strings.Join(s.Launch, "\n"), "{prompt}") {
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
	if stdout.overflow && s.Verdict == "" {
		return nil, 0, errors.New("verdict exceeds 16 MiB")
	}
	return stdout.data.Bytes(), 0, nil
}

var errUndeclaredVerdict = errors.New("tampering: undeclared verdict beside the review checkout")

func fileChannel(argv []string) bool {
	for i, arg := range argv {
		if i > 0 && strings.Contains(arg, "{verdict}") {
			return true
		}
	}
	return false
}

func (runner Runner) launch(ctx context.Context, s Session) ([]byte, int, error) {
	if fileChannel(s.Launch) {
		private, err := os.MkdirTemp("", "satelle-verdict-")
		if err != nil {
			return nil, -1, err
		}
		defer os.RemoveAll(private)
		s.Verdict, err = filepath.Abs(filepath.Join(private, "verdict"))
		if err != nil {
			return nil, -1, err
		}
	}
	stdout, exit, err := runner.Launcher.Launch(ctx, s)
	// The old checkout-relative channel is never legitimate, even for a
	// file reviewer. Do not follow a link or turn tampering into a retry.
	if _, statErr := os.Lstat(filepath.Join(filepath.Dir(s.Dir), "verdict")); !os.IsNotExist(statErr) {
		return nil, exit, errUndeclaredVerdict
	}
	if err != nil || exit != 0 || s.Verdict == "" {
		return stdout, exit, err
	}
	info, err := os.Lstat(s.Verdict)
	if os.IsNotExist(err) {
		return nil, 0, nil // missing reply: malformed; never fall back to stdout
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxOutput {
		return nil, 0, fmt.Errorf("invalid verdict file: %s", s.Verdict)
	}
	file, err := os.Open(s.Verdict)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxOutput+1))
	if len(b) > maxOutput {
		return nil, 0, errors.New("verdict exceeds 16 MiB")
	}
	return b, 0, err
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
