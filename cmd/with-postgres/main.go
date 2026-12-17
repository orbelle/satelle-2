// Command with-postgres runs a command with SATELLE_TEST_POSTGRES_URL set,
// for the Postgres tests (README, Local checks). With the variable already
// set it runs the command unchanged; otherwise it starts a throwaway
// postgres:17-alpine container with docker on a free port below the host's
// ephemeral range, exports its URL, runs the command and removes the
// container; when the container cannot be started or reached it exits 1
// with the reason and runs nothing. Without docker it runs the
// command as is, and the Postgres tests fail saying how to provide one. It
// exits with the command's status. A development tool, not shipped.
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

func main() {
	// The command shares the terminal: an interrupt reaches it directly, and
	// this process waits for it so the container is removed.
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	os.Exit(run(os.Args[1:], os.Getenv, exec.LookPath, os.Stderr))
}

// start is pgtest.Start; tests replace it.
var start = pgtest.Start

func run(args []string, getenv func(string) string, lookPath func(string) (string, error), stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: with-postgres COMMAND [ARG...]")
		return 2
	}
	env := os.Environ()
	if strings.TrimSpace(getenv(pgtest.Env)) == "" {
		if _, err := lookPath("docker"); err != nil {
			fmt.Fprintf(stderr, "with-postgres: %s is unset and docker is not on PATH: the Postgres tests will fail\n", pgtest.Env)
		} else {
			url, stop, err := start(context.Background())
			if err != nil {
				fmt.Fprintf(stderr, "with-postgres: %v\n", err)
				return 1
			}
			defer stop()
			env = append(env, pgtest.Env+"="+url)
		}
	}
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
