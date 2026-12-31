package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

const unavailable = 69

func main() {
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	os.Exit(run(os.Args[1:], os.Getenv, exec.LookPath, os.Stderr))
}

var start = pgtest.Start

func run(args []string, getenv func(string) string, lookPath func(string) (string, error), stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: with-postgres COMMAND [ARG...]")
		return 2
	}
	missing := func(cause error) int {
		fmt.Fprintln(stderr, "with-postgres: no Postgres for the tests:", strings.Join(strings.Fields(cause.Error()), " "))
		return unavailable
	}
	if address := strings.TrimSpace(getenv(pgtest.Env)); address != "" {
		server, err := pgtest.Open(context.Background(), address)
		if err != nil {
			return missing(err)
		}
		code := command(args, os.Environ(), stderr)
		if err := server.Close(context.Background()); err != nil {
			fmt.Fprintln(stderr, "with-postgres:", err)
			return max(code, 1)
		}
		return code
	}
	if _, err := lookPath("docker"); err != nil {
		return missing(fmt.Errorf("%s is unset and docker is not on PATH", pgtest.Env))
	}
	address, end, err := start(context.Background())
	if err != nil {
		return missing(fmt.Errorf("%s is unset and the container did not start: %w", pgtest.Env, err))
	}
	code := command(args, append(os.Environ(), pgtest.Env+"="+address, pgtest.Container+"=1"), stderr)
	end(code, stderr)
	return code
}

func command(args, env []string, stderr io.Writer) int {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		if code := exit.ExitCode(); code > 0 {
			return code
		}
		return 1
	}
	fmt.Fprintln(stderr, "with-postgres:", err)
	return 1
}
