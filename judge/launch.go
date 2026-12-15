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

// Launcher starts a fresh session and waits for its verdict. A successful
// launch returns the exact file (or stdout) bytes; exit 75 denotes quota.
type Launcher interface {
	Launch(context.Context, Session) (output []byte, exit int, err error)
}

type Session struct {
	Name, Agent, Dir, Prompt, Verdict, Settings string
	Launch                                      []string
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
		if key != "CLAUDECODE" && !strings.HasSuffix(key, "_SESSION_ID") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "SATELLE_SESSION="+s.Name, "SATELLE_VERDICT="+s.Verdict, "SATELLE_AGENT="+s.Agent)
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
	info, err := os.Lstat(s.Verdict)
	if os.IsNotExist(err) {
		if stdout.overflow {
			return nil, 0, errors.New("verdict exceeds 16 MiB")
		}
		return stdout.data.Bytes(), 0, nil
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
