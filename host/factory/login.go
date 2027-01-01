package factory

import (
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

const (
	ofShell  = 10 * time.Second
	Marked   = "satelle-path-of-the-login-shell"
	SayPath  = `/bin/sh -c 'printf "\n%s\n%s\n%s\n" ` + Marked + ` "$PATH" "$XDG_CONFIG_HOME"'`
	pathGood = time.Minute
)

type Programs struct {
	First string
	There []string
	Until time.Time
}

func (p *Programs) Stale() bool {
	return !time.Now().Before(p.Until) || slices.ContainsFunc(p.There, func(dir string) bool { return !Exists(dir) })
}

func (p *Programs) Learn(ctx context.Context) error {
	path, _, err := LoginEnvironment(ctx, p.First)
	if err != nil {
		return err
	}
	p.There = slices.DeleteFunc(filepath.SplitList(path), func(dir string) bool { return !Exists(dir) })
	p.Until = time.Now().Add(pathGood)
	return os.Setenv("PATH", path)
}

func LoginShell() string { return cmp.Or(os.Getenv("SHELL"), "/bin/sh") }

func LoginEnvironment(ctx context.Context, first string) (path, config string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	limited, cancel := context.WithTimeout(ctx, ofShell)
	defer cancel()
	shell := LoginShell()
	cmd := exec.CommandContext(limited, shell, "-l", "-i", "-c", SayPath)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "PATH="+first)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	_, said, found := strings.Cut(string(out), "\n"+Marked+"\n")
	path, said, _ = strings.Cut(said, "\n")
	config, _, whole := strings.Cut(said, "\n")
	switch {
	case found && whole && path != "":
		return path, config, nil
	case limited.Err() != nil:
		return "", "", fmt.Errorf("the login shell %s did not say its PATH in %s", shell, ofShell)
	case err != nil:
		return "", "", fmt.Errorf("the login shell %s did not say its PATH: %w", shell, err)
	}
	return "", "", fmt.Errorf("the login shell %s did not say its PATH", shell)
}
