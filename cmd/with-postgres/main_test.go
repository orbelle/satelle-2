package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

// AC5: with SATELLE_TEST_POSTGRES_URL set the command runs with it and no
// container starts; unset, a container is started, its URL exported and
// the container removed after the command; with neither, the command still
// runs and the tests then fail saying how to provide Postgres.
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
