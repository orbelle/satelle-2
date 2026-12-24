package testutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const SystemEnv = "GO_TEST_SYSTEM_PATH"

var agentPrograms = []string{"agy", "claude", "grok"}

func SystemPath() string { return os.Getenv(SystemEnv) }

func withoutAgents(path, into string) (string, error) {
	dirs := filepath.SplitList(path)
	for i, dir := range dirs {
		if !slices.ContainsFunc(agentPrograms, func(name string) bool {
			_, err := os.Lstat(filepath.Join(dir, name))
			return err == nil
		}) {
			continue
		}
		from, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(from)
		if err != nil {
			return "", err
		}
		if dirs[i], err = os.MkdirTemp(into, "without-"); err != nil {
			return "", err
		}
		for _, e := range entries {
			if slices.Contains(agentPrograms, e.Name()) {
				continue
			}
			if err := os.Symlink(filepath.Join(from, e.Name()), filepath.Join(dirs[i], e.Name())); err != nil {
				return "", err
			}
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator)), nil
}

type Apart struct{ M interface{ Run() int } }

func (a Apart) Run() int {
	if SystemPath() != "" {
		return a.M.Run()
	}
	dir, err := os.MkdirTemp("", "satelle-apart-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer os.RemoveAll(dir)
	called := filepath.Join(dir, "called")
	if err := setApart(dir, called); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	code := a.M.Run()
	calls, err := os.ReadFile(called)
	if errors.Is(err, fs.ErrNotExist) {
		return code
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	fmt.Fprintf(os.Stderr, "agent programs of the machine were called:\n%s", calls)
	return 1
}

func setApart(dir, called string) error {
	installed := filepath.Join(dir, "installed")
	if err := os.Mkdir(installed, 0o755); err != nil {
		return err
	}
	for _, name := range agentPrograms {
		if err := os.WriteFile(filepath.Join(installed, name), []byte(Noting(called)), 0o755); err != nil {
			return err
		}
	}
	shell := filepath.Join(dir, "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nwhile test \"$1\" != -c; do shift; done\neval \"$2\"\n"), 0o755); err != nil {
		return err
	}
	for key, path := range map[string]string{"PATH": os.Getenv("PATH"), SystemEnv: "/usr/bin:/bin"} {
		clean, err := withoutAgents(installed+string(filepath.ListSeparator)+path, dir)
		if err != nil {
			return err
		}
		if err := os.Setenv(key, clean); err != nil {
			return err
		}
	}
	return os.Setenv("SHELL", shell)
}

func Noting(called string) string {
	return fmt.Sprintf("#!/bin/sh\necho \"$0 $* in $PWD\" >> '%s'\nexit 1\n", called)
}
