package pgtest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

// AC5: with neither SATELLE_TEST_POSTGRES_URL nor docker, the Postgres tests
// fail with a message saying how to provide Postgres; they never skip.
func TestResolveWithoutPostgresSaysHow(t *testing.T) {
	noEnv := func(string) string { return "" }
	noDocker := func(string) (string, error) { return "", errors.New("not found") }
	_, _, err := resolve(noEnv, noDocker)
	if err == nil {
		t.Fatal("AC5: no Postgres and no docker must be an error")
	}
	for _, want := range []string{Env, "docker", Image, "README, Local checks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC5: the message must name %q: %v", want, err)
		}
	}
}

// AC5: given SATELLE_TEST_POSTGRES_URL, the tests use it, and never docker.
func TestResolveUsesTheVariable(t *testing.T) {
	env := func(k string) string {
		if k == Env {
			return "postgres://u@h/db"
		}
		return ""
	}
	docker := func(string) (string, error) {
		t.Fatal("AC5: docker looked up although the variable is set")
		return "", nil
	}
	u, stop, err := resolve(env, docker)
	if err != nil || u != "postgres://u@h/db" || stop != nil {
		t.Fatalf("AC5: %q %v", u, err)
	}
}

// AC5: each test has its own schema, dropped afterwards.
func TestSchemaIsOwnAndDropped(t *testing.T) {
	var first, second string
	schemaOf := func(t *testing.T) string {
		u := Schema(t)
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		var s string
		if err := conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `CREATE TABLE probe (id int)`); err != nil {
			t.Fatal(err)
		}
		return s
	}
	t.Run("first", func(t *testing.T) { first = schemaOf(t) })
	t.Run("second", func(t *testing.T) { second = schemaOf(t) })
	if first == "" || first == second || !strings.HasPrefix(first, "t_") {
		t.Fatalf("AC5: schemas %q and %q", first, second)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.schemata WHERE schema_name IN ($1, $2)`, first, second).Scan(&n); err != nil || n != 0 {
		t.Fatalf("AC5: test schemas not dropped: %d %v", n, err)
	}
}

// AC5: a host port docker picked but another container took is retried;
// any other docker failure is not.
func TestPortCollisionIsRetried(t *testing.T) {
	for msg, want := range map[string]bool{
		": docker: Error response from daemon: ... listen tcp4 127.0.0.1:32860: bind: address already in use": true,
		": Bind for 127.0.0.1:5432 failed: port is already allocated":                                         true,
		": Unable to find image 'postgres:17-alpine' locally":                                                 false,
	} {
		if got := PortCollision(msg); got != want {
			t.Errorf("AC5: PortCollision(%q) = %v, want %v", msg, got, want)
		}
	}
}

func TestAC1EphemeralStartIsReadFromTheHost(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for path, want := range map[string]int{
		write("linux", "32768\t60999\n"): 32768,
		write("narrow", "40000 60999\n"): 40000,
		write("garbage", "none\n"):       defaultEphemeralStart,
		write("empty", ""):               defaultEphemeralStart,
		filepath.Join(dir, "missing"):    defaultEphemeralStart,
		write("privileged", "500 60999"): defaultEphemeralStart,
	} {
		if got := ephemeralStart(path); got != want {
			t.Errorf("AC1: ephemeralStart(%s) = %d, want %d", filepath.Base(path), got, want)
		}
	}
	if got := ephemeralStart(portRangeFile); got <= 1024 {
		t.Errorf("AC1: this host's ephemeral start %d", got)
	}
}

func TestAC1FreePortIsBelowTheEphemeralRangeAndFree(t *testing.T) {
	for _, low := range []int{32768, 40000, 2000} {
		for range 20 {
			p, err := freePort(low)
			if err != nil {
				t.Fatalf("AC1: freePort(%d): %v", low, err)
			}
			if p < 1024 || p >= low {
				t.Fatalf("AC1: freePort(%d) = %d, outside [1024, %d)", low, p, low)
			}
			l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", p))
			if err != nil {
				t.Fatalf("AC1: port %d is not free: %v", p, err)
			}
			l.Close()
		}
	}
	if _, err := freePort(1024); err == nil {
		t.Error("AC1: no unprivileged port lies below 1024")
	}
}

func TestAC1AnAllocatedPortIsRetriedWithAnother(t *testing.T) {
	dir := fakeDocker(t, 2)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "")
	old := readyGrace
	readyGrace = 300 * time.Millisecond
	t.Cleanup(func() { readyGrace = old })
	_, _, err := Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "published port not reachable from the host") {
		t.Fatalf("AC1: %v", err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	var ports []int
	for line := range strings.SplitSeq(string(calls), "\n") {
		if !strings.HasPrefix(line, "run ") {
			continue
		}
		f := strings.Fields(line)
		for i, a := range f {
			if a == "-p" && i+1 < len(f) {
				var p int
				if _, err := fmt.Sscanf(f[i+1], "127.0.0.1:%d:5432", &p); err != nil {
					t.Fatalf("AC1: publish %q: %v", f[i+1], err)
				}
				ports = append(ports, p)
			}
		}
	}
	low := ephemeralStart(portRangeFile)
	if len(ports) != 3 {
		t.Fatalf("AC1: %d docker runs, want 3: %s", len(ports), calls)
	}
	for _, p := range ports {
		if p < 1024 || p >= low {
			t.Errorf("AC1: published %d, not below %d", p, low)
		}
	}
	if ports[0] == ports[1] && ports[1] == ports[2] {
		t.Errorf("AC1: every attempt used port %d", ports[0])
	}
	if !strings.Contains(string(calls), "rm -f -v satelle-test-postgres-") {
		t.Errorf("AC1: the container was not removed: %s", calls)
	}
}

func TestAC3ServerReadyIsTheFinalServer(t *testing.T) {
	const ready = "LOG:  database system is ready to accept connections\n"
	for logs, want := range map[string]bool{
		"":    false,
		ready: false,
		ready + "PostgreSQL init process complete; ready for start up.\n":         false,
		ready + "PostgreSQL init process complete; ready for start up.\n" + ready: true,
		"Skipping initialization\n" + ready:                                       true,
	} {
		if got := serverReady(logs); got != want {
			t.Errorf("AC3: serverReady(%q) = %v, want %v", logs, got, want)
		}
	}
}

func fakeDocker(t *testing.T, allocated int) string {
	t.Helper()
	dir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
d=%q
echo "$*" >> "$d/calls"
case "$1" in
run)
	n=$(cat "$d/runs" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$d/runs"
	if [ "$n" -le %d ]; then echo "docker: Error response from daemon: Bind for 127.0.0.1 failed: port is already allocated." >&2; exit 125; fi
	echo fakecontainer0123456789 ;;
logs)
	printf 'database system is ready to accept connections\nPostgreSQL init process complete; ready for start up.\ndatabase system is ready to accept connections\n' >&2 ;;
context)
	if [ "$2" = show ]; then echo fake-rootless; else echo unix:///fake/docker.sock; fi ;;
esac
`, dir, allocated)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestConnectGivesUpAfterItsAttemptsOnARefusedServer(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var attempts atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			attempts.Add(1)
			c.Close()
		}
	}()
	_, err = connect(context.Background(), "postgres://postgres:x@"+l.Addr().String()+"/postgres?sslmode=disable&connect_timeout=1")
	if err == nil {
		t.Fatal("connect to a server that refuses every session succeeded")
	}
	if n := attempts.Load(); n != connectAttempts {
		t.Fatalf("connect gave up after %d attempts, want %d", n, connectAttempts)
	}
}

func TestAC3TheDataFolderOfARunningContainerIsATmpfs(t *testing.T) {
	server, stop, err := Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("docker", "ps", "-q", "--filter", "publish="+u.Port()).Output()
	if err != nil {
		t.Fatal(err)
	}
	CheckDataInMemory(t, strings.TrimSpace(string(out)))
}
