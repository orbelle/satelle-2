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
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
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

const DataMount = "/var/lib/postgresql/data:size=1g"

var Settings = []string{"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"}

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
		conn, err := connect(ctx, server)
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

func CheckDataInMemory(t testing.TB, container string) {
	t.Helper()
	docker := func(args ...string) string {
		out, err := exec.Command("docker", args...).Output()
		if err != nil {
			t.Fatalf("docker %s: %v%s", args[0], err, stderr(err))
		}
		return strings.TrimSpace(string(out))
	}
	dir := docker("exec", container, "psql", "-U", "postgres", "-Atc", "SHOW data_directory")
	if kind := docker("exec", container, "stat", "-f", "-c", "%T", dir); kind != "tmpfs" {
		t.Fatalf("the data folder %s is on %s, not on a tmpfs", dir, kind)
	}
	if mounts := docker("exec", container, "grep", " "+dir+" tmpfs ", "/proc/mounts"); !strings.Contains(mounts, "size=") {
		t.Errorf("the tmpfs of the data folder %s has no size limit: %s", dir, mounts)
	}
	if volumes := docker("inspect", "-f", `{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}`, container); volumes != "" {
		t.Errorf("the container has the volumes %s", volumes)
	}
}

func Start(ctx context.Context) (string, func(), error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	password := hex.EncodeToString(b[:])
	low := ephemeralStart(portRangeFile)
	var out []byte
	var err error
	var port int
	for attempt := 1; ; attempt++ {
		if port, err = freePort(low); err != nil {
			return "", nil, err
		}
		var n [6]byte
		if _, err := rand.Read(n[:]); err != nil {
			return "", nil, err
		}
		name := "satelle-test-postgres-" + hex.EncodeToString(n[:])
		out, err = exec.CommandContext(ctx, "docker", append([]string{"run", "-d", "--rm", "--name", name, "--label", "satelle-test-postgres=1",
			"--tmpfs", DataMount, "-e", "POSTGRES_PASSWORD=" + password, "-p", fmt.Sprintf("127.0.0.1:%d:5432", port), Image}, Settings...)...).Output()
		if err == nil {
			break
		}
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
		msg := stderr(err)
		if attempt >= 8 || !portCollision(msg) || ctx.Err() != nil {
			return "", nil, fmt.Errorf("docker run %s: %v%s", Image, err, msg)
		}
		time.Sleep(time.Duration(attempt) * 100 * time.Millisecond)
	}
	id := strings.TrimSpace(string(out))
	stop := func() { _ = exec.Command("docker", "rm", "-f", "-v", id).Run() }
	u := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/postgres?sslmode=disable", password, port)
	deadline := time.Now().Add(90 * time.Second)
	var readyAt time.Time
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
		if readyAt.IsZero() {
			if logs, lerr := exec.CommandContext(ctx, "docker", "logs", id).CombinedOutput(); lerr == nil && serverReady(string(logs)) {
				readyAt = time.Now()
			}
		}
		if !readyAt.IsZero() && time.Since(readyAt) >= readyGrace {
			stop()
			return "", nil, fmt.Errorf("postgres in container %.12s logged it is ready, but 127.0.0.1:%d still refuses connections after %s (docker context %s): "+
				"published port not reachable from the host: %v", id, port, readyGrace, dockerContext(), err)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			stop()
			return "", nil, fmt.Errorf("postgres in container %.12s did not accept connections on 127.0.0.1:%d: %v", id, port, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

const portRangeFile = "/proc/sys/net/ipv4/ip_local_port_range"

const defaultEphemeralStart = 32768

var readyGrace = 10 * time.Second

func ephemeralStart(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return defaultEphemeralStart
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return defaultEphemeralStart
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n <= 1024 || n > 65535 {
		return defaultEphemeralStart
	}
	return n
}

func freePort(low int) (int, error) {
	lo := max(1024, low/2)
	if low <= lo {
		return 0, fmt.Errorf("no unprivileged port below the ephemeral range starting at %d", low)
	}
	for range 64 {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return 0, err
		}
		p := lo + int(binary.BigEndian.Uint32(b[:])%uint32(low-lo))
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			continue
		}
		_ = l.Close()
		return p, nil
	}
	return 0, fmt.Errorf("no free loopback port between %d and %d", lo, low-1)
}

func serverReady(logs string) bool {
	const ready = "database system is ready to accept connections"
	i := max(strings.LastIndex(logs, "PostgreSQL init process complete"), strings.LastIndex(logs, "Skipping initialization"))
	return i >= 0 && strings.Contains(logs[i:], ready)
}

func dockerContext() string {
	name := "unknown"
	if out, err := exec.Command("docker", "context", "show").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		name = strings.TrimSpace(string(out))
	}
	if h := os.Getenv("DOCKER_HOST"); h != "" {
		return fmt.Sprintf("%q (DOCKER_HOST %s)", name, h)
	}
	if out, err := exec.Command("docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}", name).Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return fmt.Sprintf("%q (%s)", name, strings.TrimSpace(string(out)))
	}
	return fmt.Sprintf("%q", name)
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

func connect(ctx context.Context, server string) (*pgx.Conn, error) {
	var err error
	for attempt := 1; attempt <= connectAttempts; attempt++ {
		var conn *pgx.Conn
		if conn, err = pgx.Connect(ctx, server); err == nil {
			return conn, nil
		}
		if attempt == connectAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
		}
	}
	return nil, err
}

const connectAttempts = 5
