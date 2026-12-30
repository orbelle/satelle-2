package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "with-postgres":
			os.Exit(run(os.Args[2:], os.Getenv, exec.LookPath, os.Stderr))
		case "suite":
			os.Exit(suite())
		case "fills":
			os.Exit(fills(os.Args[2]))
		}
	}
	os.Exit(pgtest.Main(m))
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

func fills(how string) int {
	ctx := context.Background()
	u := os.Getenv(pgtest.Env)
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer conn.Close(ctx)
	switch how {
	case "statement", "passes":
		if err := pgtest.Fill(ctx, u, false); err == nil || !strings.Contains(err.Error(), "No space left on device") {
			fmt.Fprintln(os.Stderr, "the database was not filled:", err)
			return 1
		}
		if how == "passes" {
			return 0
		}
	case "ends":
		if err := pgtest.Fill(ctx, u, true); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if conn.Ping(ctx) == nil {
			fmt.Fprintln(os.Stderr, "the connection was not lost")
			return 1
		}
	}
	return 3
}

func TestACommandThatFailsForLackOfRoomSaysSoInOneLine(t *testing.T) {
	pgtest.NeedsContainer(t)
	start = func(ctx context.Context) (string, func(int, io.Writer), error) {
		return pgtest.StartWithin(ctx, 128<<10)
	}
	t.Cleanup(func() { start = pgtest.Start })
	const line = "no room for the database of the tests: its container has a limit of 128 MB, and Postgres reached it\n"
	for how, want := range map[string]struct {
		code int
		said string
	}{
		"statement": {3, line},
		"ends":      {3, line},
		"room":      {3, ""},
		"passes":    {0, ""},
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			code := run([]string{os.Args[0], "fills", how}, func(string) string { return "" }, exec.LookPath, &stderr)
			if code != want.code || stderr.String() != want.said {
				t.Errorf("it ended with %d and %q, not with %d and %q", code, stderr.String(), want.code, want.said)
			}
		})
	}
}

func TestAC2TwoRunsAtOnceEachGetTheirOwnPort(t *testing.T) {
	pgtest.NeedsContainer(t)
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
	if code != unavailable {
		t.Fatalf("AC3: exit %d: %s", code, stderr.String())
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

const noPostgres = "with-postgres: no Postgres for the tests: "

func TestWithPostgres(t *testing.T) {
	started := 0
	var ended []int
	start = func(context.Context) (string, func(int, io.Writer), error) {
		started++
		return "postgres://from-container", func(code int, _ io.Writer) { ended = append(ended, code) }, nil
	}
	t.Cleanup(func() { start = pgtest.Start })
	out := t.TempDir() + "/env"
	cmd := []string{"sh", "-c", `printf '%s %s' "$` + pgtest.Env + `" "$` + pgtest.Container + `" > ` + out + `; exit 3`}
	docker := func(string) (string, error) { return "/usr/bin/docker", nil }
	noDocker := func(string) (string, error) { return "", errors.New("not found") }
	read := func() string { b, _ := os.ReadFile(out); return string(b) }

	given := pgtest.Shared(t).Address
	t.Setenv(pgtest.Env, given)
	t.Setenv(pgtest.Container, "")
	var stderr bytes.Buffer
	if code := run(cmd, os.Getenv, docker, &stderr); code != 3 || read() != given+" " || started != 0 {
		t.Fatalf("AC5: with the variable: exit %d, %d started: %s", code, started, stderr.String())
	}

	t.Setenv(pgtest.Env, "")
	if code := run(cmd, os.Getenv, docker, &stderr); code != 3 || read() != "postgres://from-container 1" || started != 1 || !slices.Equal(ended, []int{3}) {
		t.Fatalf("AC5: with docker: exit %d, given %q, %d started, ended with %v", code, read(), started, ended)
	}

	start = func(context.Context) (string, func(int, io.Writer), error) {
		return "", nil, errors.New("docker run failed")
	}
	os.Remove(out)
	stderr.Reset()
	if code := run(cmd, os.Getenv, docker, &stderr); code != unavailable || read() != "" || !strings.HasPrefix(stderr.String(), noPostgres) || !strings.Contains(stderr.String(), "docker run failed") {
		t.Fatalf("AC3: a container that failed must stop the run: exit %d, given %q, %q", code, read(), stderr.String())
	}

	stderr.Reset()
	if code := run(cmd, os.Getenv, noDocker, &stderr); code != unavailable || read() != "" || started != 1 {
		t.Fatalf("AC5: with neither: exit %d, given %q", code, read())
	}
	if want := noPostgres + pgtest.Env + " is unset and docker is not on PATH\n"; stderr.String() != want {
		t.Errorf("AC5: with neither it says %q, not %q", stderr.String(), want)
	}
	if code := run(nil, os.Getenv, noDocker, &stderr); code != 2 {
		t.Errorf("no command: %d", code)
	}
}

func stopped(t *testing.T, address, password string) (said string) {
	t.Helper()
	ran := filepath.Join(t.TempDir(), "ran")
	getenv := func(name string) string {
		if name == pgtest.Env {
			return address
		}
		return ""
	}
	docker := func(string) (string, error) {
		t.Error("docker is looked for although an address is given")
		return "", errors.New("not found")
	}
	var stderr bytes.Buffer
	if code := run([]string{"touch", ran}, getenv, docker, &stderr); code != unavailable {
		t.Errorf("it ended with %d", code)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command ran")
	}
	said = stderr.String()
	if !strings.HasPrefix(said, noPostgres) || strings.Count(said, "\n") != 1 || strings.Contains(said, password) {
		t.Errorf("it says %q", said)
	}
	return said
}

func TestAnAddressThatDoesNotAnswerStopsTheRunBeforeItsCommand(t *testing.T) {
	for _, address := range []string{"postgres://ann:a-password@127.0.0.1:1/none", "postgres://ann:a-password@127.0.0.1:none/none", "host=127.0.0.1 password=a-password"} {
		if said := stopped(t, address, "a-password"); !strings.Contains(said, pgtest.Env) {
			t.Errorf("it does not name the variable: %q", said)
		}
	}
	t.Setenv(pgtest.Env, pgtest.Shared(t).Address)
	var stderr bytes.Buffer
	if code := run([]string{"sh", "-c", "exit 1"}, os.Getenv, exec.LookPath, &stderr); code != 1 || stderr.Len() != 0 {
		t.Errorf("a command that fails ends with %d and %q", code, stderr.String())
	}
}

func TestADatabaseOfASatelleServerStopsTheRunBeforeItsCommand(t *testing.T) {
	if said := stopped(t, cloudtest.Migrated(t).Server, cloudtest.Password); !strings.Contains(said, "holds the tables of a Satelle server") {
		t.Errorf("it says %q", said)
	}
}

func TestTheContainerTestsCallNoDockerWhenAServerIsGiven(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	if err := os.WriteFile(filepath.Join(dir, "docker"), fmt.Appendf(nil, "#!/bin/sh\necho \"$*\" >> %q\nexit 1\n", calls), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := exec.Command(os.Args[0], "-test.count=1", "-test.run=^(TestAC2TwoRunsAtOnceEachGetTheirOwnPort|TestAC1AC3AC4AKilledRunLosesItsContainerAndNoOther|TestARunEndedTogetherWithItsGuardLosesItsContainer)$")
	tests.Env = append(os.Environ(), pgtest.Env+"="+pgtest.Shared(t).Address, pgtest.Container+"=", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := tests.CombinedOutput(); err != nil {
		t.Errorf("the tests of the container fail where a server is given: %v\n%s", err, out)
	}
	if called, err := os.ReadFile(calls); err == nil {
		t.Errorf("docker was called:\n%s", called)
	}
}
