package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type HostServe struct {
	PID     int
	Runtime string
}

const procRoot = "/proc"

func HostServes() (serves []HostServe, readable bool) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, false
	}
	if _, err := os.Stat(filepath.Join(procRoot, "self", "fd")); err != nil {
		return nil, false
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if s, ok := serveProcess(pid); ok {
			serves = append(serves, s)
		}
	}
	slices.SortFunc(serves, func(a, b HostServe) int { return a.PID - b.PID })
	return serves, true
}

func serveProcess(pid int) (HostServe, bool) {
	proc := filepath.Join(procRoot, strconv.Itoa(pid))
	cmdline, err := os.ReadFile(filepath.Join(proc, "cmdline"))
	if err != nil || len(cmdline) == 0 {
		return HostServe{}, false
	}
	args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	if len(args) < 2 || !slices.Contains(args[1:], "serve") || slices.ContainsFunc(args[1:], drainArg) {
		return HostServe{}, false
	}
	fds := filepath.Join(proc, "fd")
	entries, err := os.ReadDir(fds)
	if err != nil {
		return HostServe{}, false
	}
	for _, e := range entries {
		target, err := os.Readlink(filepath.Join(fds, e.Name()))
		if err == nil && filepath.IsAbs(target) && filepath.Base(target) == ServeLockFile {
			return HostServe{PID: pid, Runtime: filepath.Dir(target)}, true
		}
	}
	return HostServe{}, false
}

func drainArg(arg string) bool {
	name, value, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	return strings.HasPrefix(arg, "-") && name == "drain" && value != "false"
}

func (r Runtime) Serving(dir string) bool {
	if host, _ := os.Hostname(); r.PID <= 0 || host != r.Host {
		return false
	}
	serves, readable := HostServes()
	if !readable {
		return r.Alive()
	}
	return slices.ContainsFunc(serves, func(s HostServe) bool { return s.PID == r.PID && SameDir(s.Runtime, dir) })
}

func SameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}
