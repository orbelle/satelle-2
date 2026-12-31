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
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv(filling) != "" {
		limit = func() int { return 128 << 10 }
	}
	os.Exit(Main(m))
}

func TestResolveWithoutPostgresSaysHow(t *testing.T) {
	noDocker := func(string) (string, error) { return "", errors.New("not found") }
	_, _, err := resolve("", noDocker)
	if err == nil {
		t.Fatal("AC5: no Postgres and no docker must be an error")
	}
	for _, want := range []string{Env, "docker", Image, "README, Local checks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC5: the message must name %q: %v", want, err)
		}
	}
}

func TestResolveUsesTheVariable(t *testing.T) {
	address := Shared(t).Address
	docker := func(string) (string, error) {
		t.Fatal("AC5: docker looked up although the variable is set")
		return "", nil
	}
	s, stop, err := resolve(address, docker)
	if err != nil {
		t.Fatal(err)
	}
	if s.Address != address || stop != nil {
		t.Errorf("AC5: the tests do not use the server that they are given")
	}
	if err := s.Close(t.Context()); err != nil {
		t.Error(err)
	}
	if _, _, err := resolve("postgres://nobody@127.0.0.1:1/none", docker); err == nil {
		t.Error("a server that does not answer is used")
	}
}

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
		if !strings.HasPrefix(line, "create ") {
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
		t.Fatalf("AC1: %d containers, want 3: %s", len(ports), calls)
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

func TestTheDataOfTheContainerMayTakeAQuarterOfTheFreeMemoryFromOneToThreeGB(t *testing.T) {
	const others = "MemTotal:       98765432 kB\nMemFree:         6543210 kB\n"
	free := func(gb int) string { return fmt.Sprintf("%sMemAvailable:   %d kB\nBuffers: 5 kB\n", others, gb<<20) }
	path := os.Getenv("PATH")
	t.Setenv("DOCKER_HOST", "")
	oldFile, oldGrace := memoryFile, readyGrace
	readyGrace = 0
	t.Cleanup(func() { memoryFile, readyGrace = oldFile, oldGrace })
	for name, c := range map[string]struct {
		meminfo string
		want    string
	}{
		"2 GB free":             {free(2), "1048576k"},
		"8 GB free":             {free(8), "2097152k"},
		"64 GB free":            {free(64), "3145728k"},
		"no file":               {"", "1048576k"},
		"no line about it":      {others, "1048576k"},
		"a line with no number": {others + "MemAvailable:   much kB\n", "1048576k"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := fakeDocker(t, 0)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+path)
			memoryFile = filepath.Join(dir, "meminfo")
			if c.meminfo != "" {
				if err := os.WriteFile(memoryFile, []byte(c.meminfo), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := Start(t.Context()); err == nil || !strings.Contains(err.Error(), "published port not reachable from the host") {
				t.Fatal(err)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			if want := " --tmpfs /var/lib/postgresql/data:size=" + c.want + " "; !strings.Contains(string(calls), want) {
				t.Errorf("the container was not made with%s: %s", want, calls)
			}
		})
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
create)
	echo fakecontainer0123456789 ;;
start)
	n=$(cat "$d/runs" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$d/runs"
	if [ "$n" -le %d ]; then echo "docker: Error response from daemon: Bind for 127.0.0.1 failed: port is already allocated." >&2; exit 1; fi ;;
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

func TestAC3TheDataFolderOfARunningContainerIsATmpfs(t *testing.T) {
	NeedsContainer(t)
	server, end, err := Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer end(0, nil)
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
