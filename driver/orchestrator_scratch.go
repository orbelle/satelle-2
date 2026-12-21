package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/hook"
)

func (d *Driver) retireScratch(dir string, now time.Time) {
	name := filepath.Base(dir)
	if !hook.ScratchEnded(filepath.Dir(filepath.Dir(dir)), name, now) {
		return
	}
	ended := EndScripts(dir, 2*time.Second)
	if err := os.RemoveAll(dir); err != nil {
		d.logf("orchestrator session %s: its scratch directory cannot be removed: %v", name, err)
		return
	}
	d.logf("orchestrator session %s ended; its scratch directory is removed and %d processes started from it are ended", name, len(ended))
}

func EndScripts(dir string, grace time.Duration) []int {
	pids := ScriptProcesses(dir)
	for _, pid := range pids {
		signal(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) && slices.ContainsFunc(pids, running) {
		time.Sleep(20 * time.Millisecond)
	}
	for _, pid := range pids {
		if running(pid) {
			signal(pid, syscall.SIGKILL)
		}
	}
	return pids
}

func signal(pid int, sig syscall.Signal) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Signal(sig)
	}
}

func running(pid int) bool {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	_, after, ok := bytes.Cut(b, []byte(") "))
	return ok && len(after) > 0 && after[0] != 'Z' && after[0] != 'X'
}

func ScriptProcesses(dir string) []int {
	dirs := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dirs[0] {
		dirs = append(dirs, real)
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	children := map[int][]int{}
	var started []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		if ppid, ok := parentOf(pid); ok {
			children[ppid] = append(children[ppid], pid)
		}
		if startedFrom(pid, dirs) {
			started = append(started, pid)
		}
	}
	var out []int
	for queue := started; len(queue) > 0; queue = queue[1:] {
		pid := queue[0]
		if pid == self || slices.Contains(out, pid) {
			continue
		}
		out = append(out, pid)
		queue = append(queue, children[pid]...)
	}
	slices.Sort(out)
	return out
}

func parentOf(pid int) (int, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	_, after, ok := bytes.Cut(b, []byte(") "))
	if !ok {
		return 0, false
	}
	fields := strings.Fields(string(after))
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	return ppid, err == nil
}

func startedFrom(pid int, dirs []string) bool {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil || len(b) == 0 {
		return false
	}
	cwd, _ := os.Readlink(filepath.Join(procRoot, strconv.Itoa(pid), "cwd"))
	for _, arg := range strings.Split(strings.TrimRight(string(b), "\x00"), "\x00") {
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		p := arg
		if !filepath.IsAbs(p) {
			if cwd == "" || !strings.ContainsRune(p, filepath.Separator) && !fileAt(filepath.Join(cwd, p)) {
				continue
			}
			p = filepath.Join(cwd, p)
		}
		for _, d := range dirs {
			if rel, err := filepath.Rel(d, filepath.Clean(p)); err == nil && filepath.IsLocal(rel) {
				return true
			}
		}
	}
	return false
}

func fileAt(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}
