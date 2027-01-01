package testutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ReapEnv marks every process a test binary run under Main starts, and
// every process those start, so the run's leftovers are found by their
// environment after it ends.
const ReapEnv = "GO_TEST_REAP"

// Leftovers names what Main prints when processes outlived the suite.
const Leftovers = "testutil: processes outlived the suite"

const watchdogName = "satelle-test-watchdog"

const reapWithin = 10 * time.Second

type proc struct {
	pid, ppid, pgid int
}

func processes() map[int]proc {
	entries, _ := os.ReadDir("/proc")
	out := map[int]proc{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 3 || f[0] == "Z" || f[0] == "X" {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		pgid, _ := strconv.Atoi(f[2])
		out[pid] = proc{pid: pid, ppid: ppid, pgid: pgid}
	}
	return out
}

func fields(pid int, name string) []string {
	b, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), name))
	return strings.Split(string(b), "\x00")
}

func namesDir(pid int, dir string) bool {
	if cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd")); err == nil && under(cwd, dir) {
		return true
	}
	for _, f := range append(fields(pid, "cmdline"), fields(pid, "environ")...) {
		if strings.Contains(f, dir) {
			return true
		}
	}
	return false
}

func under(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

func carries(pid int, mark, folder string) bool {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
	if errors.Is(err, fs.ErrPermission) {
		return strings.Contains(strings.Join(fields(pid, "cmdline"), " "), folder)
	}
	for _, f := range strings.Split(string(b), "\x00") {
		if f == mark {
			return true
		}
	}
	return false
}

func matching(match func(int) bool) []int {
	all := processes()
	self := os.Getpid()
	picked := map[int]bool{}
	for pid := range all {
		if pid != self && match(pid) {
			picked[pid] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for pid, p := range all {
			if !picked[pid] && pid != self && picked[p.ppid] {
				picked[pid], grew = true, true
			}
		}
	}
	var out []int
	for pid := range picked {
		out = append(out, pid)
	}
	return out
}

// ProcessesUnder lists the running processes whose working directory,
// command line or environment names dir, with their descendants.
func ProcessesUnder(dir string) []int {
	return matching(func(pid int) bool { return namesDir(pid, dir) })
}

func kill(pids []int) {
	own := ownGroup()
	all := processes()
	for _, pid := range pids {
		if p, ok := all[pid]; ok && p.pgid != own && p.pgid > 1 {
			killGroup(p.pgid)
		}
		killProcess(pid)
	}
}

func reap(find func() []int, within time.Duration) (found, left []int) {
	found = find()
	for deadline, left := time.Now().Add(within), found; ; time.Sleep(20 * time.Millisecond) {
		if len(left) == 0 || time.Now().After(deadline) {
			return found, left
		}
		kill(left)
		left = find()
	}
}

// Reap stops, when the test ends by pass or fail, every process that names
// dir and the process group of each, and waits until they have exited.
func Reap(t testing.TB, dir string) {
	t.Helper()
	t.Cleanup(func() {
		if _, left := reap(func() []int { return ProcessesUnder(dir) }, reapWithin); len(left) != 0 {
			t.Errorf("processes under %s cannot be stopped: %v", dir, left)
		}
	})
}

const watchdog = `binary=$1 mark=$2 own=$3 folder=$4
while kill -0 "$binary" 2>/dev/null; do sleep 0.5; done
found=1
while [ -n "$found" ]; do
	found=
	for f in $(grep -slzxF -- "$mark" /proc/[0-9]*/environ; grep -slzF -- "$folder" /proc/[0-9]*/cmdline); do
		p=${f%/*}
		n=${p#/proc/}
		[ "$n" = "$$" ] && continue
		if [ "$f" = "$p/cmdline" ]; then
			[ -e "$p/environ" ] && [ ! -r "$p/environ" ] || continue
		fi
		found=1
		s=$(cat "$p/stat" 2>/dev/null) || continue
		set -- ${s##*") "}
		g=$3
		if [ -n "$g" ] && [ "$g" -gt 1 ] && [ "$g" != "$own" ] && [ "$g" != "$$" ]; then
			kill -9 "-$g" 2>/dev/null
		fi
		kill -9 "$n" 2>/dev/null
	done
	[ -z "$found" ] || sleep 0.1
done
rm -rf "$folder"
`

func Main(m interface{ Run() int }) int {
	folder, err := os.MkdirTemp("", "go-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	mark := fmt.Sprintf("%s=%d-%d", ReapEnv, os.Getpid(), time.Now().UnixNano())
	k, v, _ := strings.Cut(mark, "=")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, ReapEnv+"=") {
			env = append(env, e)
		}
	}
	dog := exec.Command("/bin/sh", "-c", watchdog, watchdogName, strconv.Itoa(os.Getpid()), mark, strconv.Itoa(ownGroup()), folder)
	dog.Env = env
	detach(dog)
	if err := dog.Start(); err == nil {
		defer stopWatchdog(dog)
	}
	os.Setenv(k, v)
	os.Setenv("TMPDIR", folder)
	os.Setenv("GOTMPDIR", folder)
	code := stopped(m.Run(), mark, folder, dog)
	if err := os.RemoveAll(folder); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return max(code, 1)
	}
	return code
}

func stopped(code int, mark, folder string, dog *exec.Cmd) int {
	marked := func() []int {
		return matching(func(pid int) bool {
			return carries(pid, mark, folder) && (dog.Process == nil || pid != dog.Process.Pid)
		})
	}
	left := marked()
	for deadline := time.Now().Add(2 * time.Second); len(left) != 0 && time.Now().Before(deadline); left = marked() {
		time.Sleep(50 * time.Millisecond)
	}
	if len(left) == 0 {
		return code
	}
	named := describe(left)
	_, still := reap(marked, reapWithin)
	fmt.Fprintf(os.Stderr, "%s: %s\n", Leftovers, named)
	if len(still) != 0 {
		fmt.Fprintf(os.Stderr, "testutil: cannot stop %v\n", still)
	}
	return 1
}

func stopWatchdog(dog *exec.Cmd) {
	killGroup(dog.Process.Pid)
	_ = dog.Process.Kill()
	_ = dog.Wait()
}

func describe(pids []int) string {
	var parts []string
	for _, pid := range pids {
		parts = append(parts, fmt.Sprintf("%d %q", pid, strings.Join(fields(pid, "cmdline"), " ")))
	}
	return strings.Join(parts, "; ")
}
