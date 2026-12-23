package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

// AC5: with SATELLE_TEST_POSTGRES_URL set the command runs with it and no
// container starts; unset, a container is started, its URL exported and
// the container removed after the command; with neither, the command still
// runs and the tests then fail saying how to provide Postgres.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "with-postgres":
			os.Exit(run(os.Args[2:], os.Getenv, exec.LookPath, os.Stderr))
		case "suite":
			os.Exit(suite())
		}
	}
	os.Exit(m.Run())
}

func suite() int {
	ctx := context.Background()
	u := os.Getenv(pgtest.Env)
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE probe (id int); INSERT INTO probe VALUES (1)`); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(conn.Config().Port)
	return 0
}

func TestAC2TwoRunsAtOnceEachGetTheirOwnPort(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("AC2 needs docker: %v", err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, pgtest.Env+"=") {
			env = append(env, kv)
		}
	}
	var wg sync.WaitGroup
	ports := make([]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			c := exec.Command(os.Args[0], "with-postgres", os.Args[0], "suite")
			c.Env = env
			var stderr bytes.Buffer
			c.Stderr = &stderr
			out, err := c.Output()
			if err != nil {
				errs[i] = fmt.Errorf("%v: %s", err, stderr.String())
			}
			ports[i] = strings.TrimSpace(string(out))
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("AC2: run %d: %v", i, err)
		}
	}
	if ports[0] == "" || ports[0] == ports[1] {
		t.Fatalf("AC2: ports %q and %q", ports[0], ports[1])
	}
}

func TestAC3UnreachablePublishedPortStopsWithTheReason(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
echo "$*" >> %[1]q/calls
case "$1" in
create) echo fakecontainer0123456789 ;;
logs) printf 'PostgreSQL init process complete; ready for start up.\ndatabase system is ready to accept connections\n' >&2 ;;
context) if [ "$2" = show ]; then echo fake-rootless; else echo unix:///fake/docker.sock; fi ;;
esac
`, dir)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "")
	t.Setenv(pgtest.Env, "")
	ran := filepath.Join(dir, "ran")
	var stderr bytes.Buffer
	code := run([]string{"sh", "-c", "touch " + ran}, os.Getenv, exec.LookPath, &stderr)
	if code == 0 {
		t.Fatalf("AC3: exit 0: %s", stderr.String())
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("AC3: the command ran although Postgres was unreachable")
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	var port string
	for _, f := range strings.Fields(string(calls)) {
		if p, ok := strings.CutPrefix(f, "127.0.0.1:"); ok {
			port, _, _ = strings.Cut(p, ":")
		}
	}
	msg := stderr.String()
	for _, want := range []string{"127.0.0.1:" + port + " ", "fake-rootless", "published port not reachable from the host", "10s"} {
		if port == "" || !strings.Contains(msg, want) {
			t.Errorf("AC3: the message must name %q: %s", want, msg)
		}
	}
	if !strings.Contains(string(calls), "rm -f -v satelle-test-postgres-") {
		t.Errorf("AC3: the container was not removed: %s", calls)
	}
}

func TestWithPostgres(t *testing.T) {
	started, stopped := 0, 0
	start = func(context.Context) (string, func(), error) {
		started++
		return "postgres://from-container", func() { stopped++ }, nil
	}
	t.Cleanup(func() { start = pgtest.Start })
	out := t.TempDir() + "/env"
	cmd := []string{"sh", "-c", `printf %s "$` + pgtest.Env + `" > ` + out + `; exit 3`}
	docker := func(string) (string, error) { return "/usr/bin/docker", nil }
	noDocker := func(string) (string, error) { return "", errors.New("not found") }
	read := func() string { b, _ := os.ReadFile(out); return string(b) }

	t.Setenv(pgtest.Env, "postgres://given")
	var stderr bytes.Buffer
	if code := run(cmd, os.Getenv, docker, &stderr); code != 3 || read() != "postgres://given" || started != 0 {
		t.Fatalf("AC5: with the variable: exit %d, url %q, %d started", code, read(), started)
	}

	t.Setenv(pgtest.Env, "")
	if code := run(cmd, os.Getenv, docker, &stderr); code != 3 || read() != "postgres://from-container" || started != 1 || stopped != 1 {
		t.Fatalf("AC5: with docker: exit %d, url %q, %d started, %d stopped", code, read(), started, stopped)
	}

	start = func(context.Context) (string, func(), error) { return "", nil, errors.New("docker run failed") }
	os.Remove(out)
	stderr.Reset()
	if code := run(cmd, os.Getenv, docker, &stderr); code != 1 || read() != "" || !strings.Contains(stderr.String(), "docker run failed") {
		t.Fatalf("AC3: a container that failed must stop the run: exit %d, url %q, %q", code, read(), stderr.String())
	}

	stderr.Reset()
	if code := run(cmd, os.Getenv, noDocker, &stderr); code != 3 || read() != "" || started != 1 {
		t.Fatalf("AC5: with neither: exit %d, url %q", code, read())
	}
	if !strings.Contains(stderr.String(), "docker is not on PATH") {
		t.Errorf("AC5: no warning: %q", stderr.String())
	}
	if code := run(nil, os.Getenv, noDocker, &stderr); code != 2 {
		t.Errorf("no command: %d", code)
	}
}
