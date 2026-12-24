package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type runs func() int

func (r runs) Run() int { return r() }

func apart(t *testing.T, run runs) int {
	t.Helper()
	for _, key := range []string{"PATH", "SHELL"} {
		t.Setenv(key, os.Getenv(key))
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv(SystemEnv, "")
	return Apart{M: run}.Run()
}

func putProgram(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho "+name+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestTheProgramsOfAMachineAreFoundWithoutItsAgents(t *testing.T) {
	mixed, plain := t.TempDir(), t.TempDir()
	for _, name := range append([]string{"beside"}, agentPrograms...) {
		putProgram(t, mixed, name)
	}
	putProgram(t, plain, "other")
	path, err := withoutAgents(mixed+":"+plain, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if dirs := filepath.SplitList(path); len(dirs) != 2 || dirs[1] != plain {
		t.Errorf("the path became %s, and %s holds no agent", path, plain)
	}
	t.Setenv("PATH", path)
	for _, name := range []string{"beside", "other"} {
		if out, err := exec.Command(name).Output(); err != nil || strings.TrimSpace(string(out)) != name {
			t.Errorf("%s said %q, %v", name, out, err)
		}
	}
	for _, name := range agentPrograms {
		if found, err := exec.LookPath(name); err == nil {
			t.Errorf("%s is found at %s", name, found)
		}
	}
}

func TestARunThatCallsAnInstalledAgentFails(t *testing.T) {
	if code := apart(t, func() int {
		for _, name := range agentPrograms {
			if exec.Command(name).Run() == nil {
				t.Errorf("%s was run", name)
			}
		}
		return 0
	}); code != 0 {
		t.Errorf("a run that finds no agent ended with %d", code)
	}
	if code := apart(t, func() int {
		found, err := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "*", "installed", "grok"))
		if err != nil || len(found) != 1 {
			t.Fatalf("the installed grok is at %v, %v", found, err)
		}
		exec.Command(found[0]).Run()
		return 0
	}); code != 1 {
		t.Errorf("a run that calls an installed agent ended with %d", code)
	}
}

func TestTheLoginShellOfATestKeepsThePathItIsGiven(t *testing.T) {
	apart(t, func() int {
		cmd := exec.Command(os.Getenv("SHELL"), "-l", "-i", "-c", `echo "$PATH"`)
		cmd.Env = append(os.Environ(), "PATH=/only/here")
		if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "/only/here" {
			t.Errorf("the login shell has the PATH %q, %v", out, err)
		}
		return 0
	})
}
