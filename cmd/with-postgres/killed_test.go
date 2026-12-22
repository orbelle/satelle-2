package main

import (
	"bufio"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func withPostgres(t *testing.T, env ...string) *exec.Cmd {
	t.Helper()
	c := exec.Command(os.Args[0], "with-postgres", "sh", "-c", `echo "$`+pgtest.Env+`"; exec sleep 300`)
	c.Env = append(append(os.Environ(), pgtest.Env+"="), env...)
	c.Stderr = os.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return c
}

func startLive(t *testing.T) (c *exec.Cmd, server, container string) {
	t.Helper()
	c = withPostgres(t)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		_ = c.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the run did not start: %v", err)
	}
	server = strings.TrimSpace(line)
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	container = docker(t, "ps", "-q", "--no-trunc", "--filter", "publish="+u.Port())
	if container == "" {
		t.Fatalf("no container publishes %s", u.Port())
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", container).Run() })
	return c, server, container
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).Output()
	if err != nil {
		t.Fatalf("docker %s: %v", args[0], err)
	}
	return strings.TrimSpace(string(out))
}

func exists(t *testing.T, container string) bool {
	t.Helper()
	return docker(t, "ps", "-aq", "--filter", "id="+container) != ""
}

func within(limit time.Duration, done func() bool) bool {
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if done() {
			return true
		}
	}
	return done()
}

func TestAC1AC3AC4AKilledRunLosesItsContainerAndNoOther(t *testing.T) {
	other := docker(t, "create", "--name", "satelle-test-postgres-other-"+strings.ToLower(rand.Text()),
		"--label", "satelle-test-postgres=1", pgtest.Image)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", other).Run() })
	_, server, live := startLive(t)
	for name, whole := range map[string]bool{"the process": false, "its group": true} {
		t.Run(name, func(t *testing.T) {
			c, _, container := startLive(t)
			pid := c.Process.Pid
			if whole {
				pid = -pid
			}
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			if !within(time.Minute, func() bool { return !exists(t, container) }) {
				t.Fatalf("AC1: container %.12s is there 60 seconds after its run was killed", container)
			}
		})
	}
	conn, err := pgx.Connect(t.Context(), server)
	if err != nil {
		t.Fatalf("AC3: the live run lost container %.12s: %v", live, err)
	}
	defer conn.Close(t.Context())
	if err := conn.Ping(t.Context()); err != nil {
		t.Errorf("AC3: %v", err)
	}
	if !exists(t, other) {
		t.Error("AC4: a container that with-postgres did not start is gone")
	}
}

func TestAC1ARunKilledWhileItsContainerStartsLeavesNone(t *testing.T) {
	for name, run := range map[string]string{
		"before docker names it": "touch starting; sleep 1; touch container; echo fakecontainer0123456789",
		"after docker names it":  "echo fakecontainer0123456789; touch starting; sleep 1; touch container",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script := fmt.Sprintf(`#!/bin/sh
cd %q
case "$1" in
run) %s ;;
rm) rm container && touch removed ;;
esac
`, dir, run)
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			c := withPostgres(t, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			there := func(name string) func() bool {
				return func() bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
			}
			starting := within(time.Minute, there("starting"))
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			_ = c.Wait()
			if !starting {
				t.Fatal("the container was never started")
			}
			if !within(time.Minute, there("removed")) {
				t.Fatal("AC1: the container that was starting was not removed")
			}
		})
	}
}
