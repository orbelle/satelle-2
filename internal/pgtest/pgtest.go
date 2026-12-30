package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	Env       = "SATELLE_TEST_POSTGRES_URL"
	Container = "SATELLE_TEST_POSTGRES_CONTAINER"

	Image = "postgres:17-alpine"
)

const tied = `docker-entrypoint.sh "$@" & cat >/dev/null`

var memoryFile = "/proc/meminfo"

var Settings = []string{"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off", "-c", "max_wal_size=128MB", "-c", "max_connections=1000"}

var (
	given     = strings.TrimSpace(os.Getenv(Env))
	contained = os.Getenv(Container) == "1"

	once    sync.Once
	shared  *Server
	stopFn  func()
	openErr error
)

func Main(m *testing.M, after ...func()) int {
	code := m.Run()
	for _, do := range after {
		do()
	}
	if stopFn != nil {
		stopFn()
	} else if shared != nil {
		if err := shared.Close(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = max(code, 1)
		}
	}
	return code
}

func resolve(address string, lookPath func(string) (string, error)) (*Server, func(), error) {
	if address != "" {
		s, err := Open(context.Background(), address)
		return s, nil, err
	}
	if _, err := lookPath("docker"); err != nil {
		return nil, nil, missing(errors.New("docker is not on PATH"))
	}
	address, stop, err := Start(context.Background())
	if err != nil {
		return nil, nil, missing(err)
	}
	s, err := Open(context.Background(), address)
	if err != nil {
		stop()
		return nil, nil, missing(err)
	}
	return s, stop, nil
}

func missing(cause error) error {
	return fmt.Errorf("the Postgres tests need a Postgres server: set %s to a database URL whose user may create schemas, databases and roles, "+
		"or install docker so the tests start a throwaway %s container (see README, Local checks): %v", Env, Image, cause)
}

func Shared(t testing.TB) *Server {
	t.Helper()
	once.Do(func() { shared, stopFn, openErr = resolve(given, exec.LookPath) })
	if openErr != nil {
		t.Fatal(openErr)
	}
	return shared
}

func NeedsContainer(t testing.TB) {
	t.Helper()
	if given != "" && !contained {
		t.Skipf("%s names the Postgres server of this machine, and this is a test of the container", Env)
	}
}

func CheckDataInMemory(t testing.TB, container string) {
	t.Helper()
	docker := func(args ...string) string {
		cmd := exec.Command("docker", args...)
		cmd.Stderr = t.Output()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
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

func dataMount() string {
	return fmt.Sprintf("/var/lib/postgresql/data:size=%dk", min(max(freeMemory()/4, 1<<20), 3<<20))
}

func freeMemory() int {
	b, _ := os.ReadFile(memoryFile)
	_, rest, _ := strings.Cut(string(b), "MemAvailable:")
	kb := 0
	if _, err := fmt.Sscan(rest, &kb); err != nil {
		return 0
	}
	return kb
}

func Start(ctx context.Context) (string, func(), error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	password := hex.EncodeToString(b[:])
	id, port, stop, err := publish(ctx, "satelle-test-postgres-", 5432, append([]string{"--rm", "--label", "satelle-test-postgres=1",
		"--tmpfs", dataMount(), "-e", "POSTGRES_PASSWORD=" + password,
		"--entrypoint", "sh", Image, "-c", tied, "sh", "postgres"}, Settings...)...)
	if err != nil {
		return "", nil, err
	}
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

func publish(ctx context.Context, prefix string, inner int, args ...string) (id string, port int, remove func(), err error) {
	low := ephemeralStart(portRangeFile)
	for attempt := 1; ; attempt++ {
		if port, err = freePort(low); err != nil {
			return "", 0, nil, err
		}
		var n [6]byte
		if _, err := rand.Read(n[:]); err != nil {
			return "", 0, nil, err
		}
		id, remove, err = run(ctx, prefix+hex.EncodeToString(n[:]), append([]string{"-p", fmt.Sprintf("127.0.0.1:%d:%d", port, inner)}, args...)...)
		if err == nil {
			return id, port, remove, nil
		}
		if attempt >= 8 || !PortCollision(err.Error()) || ctx.Err() != nil {
			return "", 0, nil, err
		}
		time.Sleep(time.Duration(attempt) * 100 * time.Millisecond)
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

func PortCollision(msg string) bool {
	return strings.Contains(msg, "address already in use") || strings.Contains(msg, "port is already allocated")
}
