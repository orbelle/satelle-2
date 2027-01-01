package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
)

const noBase = "SATELLE_SERVER_BASE_URL is not set"

var used []byte

func collections() uint32 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.NumGC
}

func limitLine(t *testing.T, logged string) string {
	t.Helper()
	var found []string
	for line := range strings.Lines(logged) {
		if strings.Contains(line, "memory limit") {
			found = append(found, strings.TrimSpace(line))
		}
	}
	if len(found) != 1 {
		t.Fatalf("the log has %d lines about the memory limit, and not one:\n%s", len(found), logged)
	}
	return found[0]
}

func TestTheServerTakesThreeQuartersOfTheMemoryOfItsMachineOrOfASmallerContainer(t *testing.T) {
	limit, proc, cgroup := debug.SetMemoryLimit(-1), procDir, cgroupDir
	t.Cleanup(func() {
		debug.SetMemoryLimit(limit)
		procDir, cgroupDir, reserved = proc, cgroup, nil
	})
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv("SATELLE_SERVER_BASE_URL", "")
	const machine, own = "MemFree: 5 kB\nMemTotal:        1000000 kB\n", "0::/apps/server\n"
	const unread = "is not set, because the memory of the machine cannot be read: "
	for _, c := range []struct {
		what, meminfo, group string
		limits               map[string]string
		want                 int64
		says                 string
	}{
		{"no group", machine, "", nil, 768000000, "of the machine"},
		{"a group without a limit", machine, own, map[string]string{"apps/server": "max"}, 768000000, "of the machine"},
		{"a limit above the machine", machine, own, map[string]string{"apps/server": "2048000000"}, 768000000, "of the machine"},
		{"a limit below the machine", machine, own, map[string]string{"apps/server": "512000000"}, 384000000, "of the container"},
		{"a lower limit in the group above", machine, own, map[string]string{"apps": "400000000", "apps/server": "512000000"}, 300000000, "of the container"},
		{"a container that sees only itself", machine, "0::/\n", map[string]string{"": "512000000"}, 384000000, "of the container"},
		{"no meminfo", "", own, map[string]string{"apps/server": "512000000"}, math.MaxInt64, unread},
		{"a meminfo without the memory", "MemFree: 5 kB\n", own, map[string]string{"apps/server": "512000000"}, math.MaxInt64, unread},
	} {
		t.Run(c.what, func(t *testing.T) {
			procDir, cgroupDir = t.TempDir(), t.TempDir()
			write := func(file, text string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if c.meminfo != "" {
				write(filepath.Join(procDir, "meminfo"), c.meminfo)
			}
			if c.group != "" {
				write(filepath.Join(procDir, "self", "cgroup"), c.group)
			}
			for group, most := range c.limits {
				write(filepath.Join(cgroupDir, group, "memory.max"), most+"\n")
			}
			debug.SetMemoryLimit(math.MaxInt64)
			var logged cloudtest.Log
			err := service.Program{Name: cloud.ServerName, Open: open}.Run(t.Context(), []string{"serve", "--addr", "127.0.0.1:0"}, io.Discard, &logged)
			if err == nil || err.Error() != noBase {
				t.Fatalf("the server ended with %v", err)
			}
			if got := debug.SetMemoryLimit(-1); got != c.want {
				t.Errorf("the limit is %d, and not %d", got, c.want)
			}
			says := c.says
			if says != unread {
				says = fmt.Sprintf("is %d bytes, three quarters of the memory %s", c.want, c.says)
			}
			if line := limitLine(t, logged.String()); !strings.Contains(line, says) {
				t.Errorf("the log says %q, and not %q", line, says)
			}
			if c.says != unread {
				runtime.GC()
				before := collections()
				for range 40 {
					used = make([]byte, 1<<20)
				}
				if now := collections(); now != before {
					t.Errorf("with 40 MB of new data garbage is collected %d times", now-before)
				}
			}
		})
	}
}

func TestAMemoryLimitInGOMEMLIMITStaysAsItIsSet(t *testing.T) {
	program := filepath.Join(t.TempDir(), "satelle-server")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for set, says := range map[string]string{
		"64MiB":   `is 67108864 bytes, from GOMEMLIMIT$`,
		"1000TiB": `is 1099511627776000 bytes, from GOMEMLIMIT$`,
		"":        `is [1-9]\d* bytes, three quarters of the memory of the (machine|container)$`,
	} {
		serve := exec.Command(program, "serve", "--addr", "127.0.0.1:0")
		serve.Env = append(os.Environ(), "GOMEMLIMIT="+set, "SATELLE_SERVER_BASE_URL=")
		out, err := serve.CombinedOutput()
		if err == nil || !strings.Contains(string(out), noBase) {
			t.Fatalf("with GOMEMLIMIT=%s the server ended with %v\n%s", set, err, out)
		}
		if line := limitLine(t, string(out)); !regexp.MustCompile(says).MatchString(line) {
			t.Errorf("with GOMEMLIMIT=%s the log says %q", set, line)
		}
	}
}
