// Package pgtest gives tests a real Postgres server: the one
// SATELLE_TEST_POSTGRES_URL names, or else a throwaway postgres:17-alpine
// container started with docker on a free port and removed afterwards.
// Each test gets its own schema, dropped when it ends. With neither docker
// nor the variable a test fails, saying how to provide Postgres: the tests
// never skip.
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Env names the server tests use instead of starting a container. Its user
// must be allowed to create schemas.
const Env = "SATELLE_TEST_POSTGRES_URL"

// Image is the container image started when Env is unset.
const Image = "postgres:17-alpine"

var (
	once    sync.Once
	shared  string
	stopFn  func()
	openErr error
)

// Main runs a package's tests (from its TestMain) and then removes the
// container they started, if any.
func Main(m *testing.M) int {
	code := m.Run()
	if stopFn != nil {
		stopFn()
	}
	return code
}

// resolve finds the server: getenv(Env), else a container when lookPath
// finds docker, else an error saying how to provide one.
func resolve(getenv func(string) string, lookPath func(string) (string, error)) (string, func(), error) {
	if u := strings.TrimSpace(getenv(Env)); u != "" {
		return u, nil, nil
	}
	if _, err := lookPath("docker"); err != nil {
		return "", nil, missing(errors.New("docker is not on PATH"))
	}
	u, stop, err := Start(context.Background())
	if err != nil {
		return "", nil, missing(err)
	}
	return u, stop, nil
}

func missing(cause error) error {
	return fmt.Errorf("the Postgres tests need a Postgres server: set %s to a database URL whose user may create schemas, "+
		"or install docker so the tests start a throwaway %s container (see README, Local checks): %v", Env, Image, cause)
}

// URL returns the server's URL, starting the container on first use.
func URL(t testing.TB) string {
	t.Helper()
	once.Do(func() { shared, stopFn, openErr = resolve(os.Getenv, exec.LookPath) })
	if openErr != nil {
		t.Fatal(openErr)
	}
	return shared
}

// Schema creates a fresh schema for t, drops it when t ends, and returns
// the server's URL with that schema as its search_path. Close every
// connection to it before t ends (register the close after Schema).
func Schema(t testing.TB) string {
	t.Helper()
	server := URL(t)
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("%s must be a postgres:// URL", Env)
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	schema := "t_" + hex.EncodeToString(b[:])
	run := func(sql string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, server)
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, sql)
		return err
	}
	if err := run(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		if err := run(`DROP SCHEMA ` + schema + ` CASCADE`); err != nil {
			t.Errorf("drop test schema %s: %v", schema, err)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// Start runs a throwaway Image container on a free loopback port, waits
// until it accepts connections and returns its URL and a function that
// removes it.
func Start(ctx context.Context) (string, func(), error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	password := hex.EncodeToString(b[:])
	var out []byte
	var err error
	// Docker picks the host port. Rootless docker can pick one another
	// process (another test package's container) is taking at that moment,
	// so a port collision is tried again with a fresh container.
	for attempt := 1; ; attempt++ {
		var n [6]byte
		if _, err := rand.Read(n[:]); err != nil {
			return "", nil, err
		}
		name := "satelle-test-postgres-" + hex.EncodeToString(n[:])
		out, err = exec.CommandContext(ctx, "docker", "run", "-d", "--rm", "--name", name, "--label", "satelle-test-postgres=1",
			"-e", "POSTGRES_PASSWORD="+password, "-p", "127.0.0.1::5432", Image,
			"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off").Output()
		if err == nil {
			break
		}
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
		msg := stderr(err)
		if attempt >= 5 || !portCollision(msg) || ctx.Err() != nil {
			return "", nil, fmt.Errorf("docker run %s: %v%s", Image, err, msg)
		}
		time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
	}
	id := strings.TrimSpace(string(out))
	stop := func() { _ = exec.Command("docker", "rm", "-f", "-v", id).Run() }
	out, err = exec.CommandContext(ctx, "docker", "port", id, "5432/tcp").Output()
	if err != nil {
		stop()
		return "", nil, fmt.Errorf("docker port: %v%s", err, stderr(err))
	}
	hostPort, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	u := fmt.Sprintf("postgres://postgres:%s@%s/postgres?sslmode=disable", password, strings.TrimSpace(hostPort))
	deadline := time.Now().Add(90 * time.Second)
	for {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := pgx.Connect(c, u)
		if err == nil {
			err = conn.Ping(c)
			conn.Close(c)
		}
		cancel()
		if err == nil {
			return u, stop, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			stop()
			return "", nil, fmt.Errorf("postgres in container %.12s did not accept connections: %v", id, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// portCollision reports whether docker run's error is a host port that
// was already taken.
func portCollision(msg string) bool {
	return strings.Contains(msg, "address already in use") || strings.Contains(msg, "port is already allocated")
}

func stderr(err error) string {
	var x *exec.ExitError
	if errors.As(err, &x) && len(x.Stderr) != 0 {
		return ": " + strings.TrimSpace(string(x.Stderr))
	}
	return ""
}
