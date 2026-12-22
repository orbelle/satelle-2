package host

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
	marked   = "satelle-path-of-the-login-shell"
	sayPath  = `/bin/sh -c 'printf "\n%s\n%s\n%s\n" ` + marked + ` "$PATH" "$XDG_CONFIG_HOME"'`
	pathGood = time.Minute
)

type programs struct {
	first string
	there []string
	until time.Time
}

func (p *programs) stale() bool {
	return !time.Now().Before(p.until) || slices.ContainsFunc(p.there, func(dir string) bool { return !exists(dir) })
}

func (p *programs) learn(ctx context.Context) error {
	path, _, err := loginEnvironment(ctx, p.first)
	if err != nil {
		return err
	}
	p.there = slices.DeleteFunc(filepath.SplitList(path), func(dir string) bool { return !exists(dir) })
	p.until = time.Now().Add(pathGood)
	return os.Setenv("PATH", path)
}

func loginShell() string { return cmp.Or(os.Getenv("SHELL"), "/bin/sh") }

func loginEnvironment(ctx context.Context, first string) (path, config string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	limited, cancel := context.WithTimeout(ctx, ofShell)
	defer cancel()
	shell := loginShell()
	cmd := exec.CommandContext(limited, shell, "-l", "-i", "-c", sayPath)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "PATH="+first)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	_, said, found := strings.Cut(string(out), "\n"+marked+"\n")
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
