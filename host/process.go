package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ofScript = "script"
	ofAgent  = "agent"
)

const register = `{ echo $$; LC_ALL=C ps -o lstart= -p $$; } > "$0" && exec "$@"`

func (f *Factory) registered(kind string) (file string, through []string, err error) {
	if err := os.MkdirAll(f.runtime("running"), 0o755); err != nil {
		return "", nil, err
	}
	file = f.runtime("running", kind+"-"+newUUID())
	return file, []string{"/bin/sh", "-c", register, file}, nil
}

type group struct {
	id    int
	began string
}

func groupIn(file string) group {
	data, _ := os.ReadFile(file)
	id, began, _ := strings.Cut(string(data), "\n")
	n, _ := strconv.Atoi(id)
	return group{n, strings.TrimSpace(began)}
}

func (g group) ours() bool {
	cmd := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(g.id))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	now := strings.TrimSpace(string(out))
	if now == "" || g.began == "" {
		return true
	}
	a, first := time.Parse("Mon Jan _2 15:04:05 2006", now)
	b, second := time.Parse("Mon Jan _2 15:04:05 2006", g.began)
	return first == nil && second == nil && a.Sub(b).Abs() <= 2*time.Second
}

func end(file string) {
	if g := groupIn(file); g.id > 1 && syscall.Kill(-g.id, 0) == nil && g.ours() {
		syscall.Kill(-g.id, syscall.SIGKILL)
		for range 100 {
			if syscall.Kill(-g.id, 0) != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	os.Remove(file)
}

func (f *Factory) runningFiles() []string {
	files, _ := filepath.Glob(f.runtime("running", "*-*"))
	return files
}

type Caller struct {
	engine.Actor
	Inside string
}

func (f *Factory) Caller(roles map[string][]string) (Caller, error) {
	inside := f.inside()
	switch {
	case inside == ofScript:
		return Caller{satelle, inside}, nil
	case inside != "":
		return Caller{engine.Actor{Name: ofAgent, Kind: ledger.KindAgent}, inside}, nil
	}
	if program := agentAround(); program != "" {
		return Caller{engine.Actor{Name: program, Kind: ledger.KindAgent}, ""}, nil
	}
	name, err := Username()
	return Caller{engine.Actor{Name: name, Kind: ledger.KindPerson, Roles: roles[name]}, ""}, err
}

func (f *Factory) inside() string {
	kind := ""
	if os.Getenv("SATELLE_ITEM") != "" {
		kind = ofScript
	}
	above := ancestors()
	for _, file := range f.runningFiles() {
		of, _, _ := strings.Cut(filepath.Base(file), "-")
		g := groupIn(file)
		if slices.Contains(above, g.id) && g.ours() && (of == ofAgent || kind == "") {
			kind = of
		}
	}
	if os.Getenv("SATELLE_SESSION") != "" {
		kind = ofAgent
	}
	return kind
}

func ancestors() []int {
	out, _ := exec.Command("ps", "-A", "-o", "pid=,ppid=,pgid=").Output()
	type entry struct{ parent, group int }
	table := map[int]entry{}
	for line := range strings.Lines(string(out)) {
		if v := strings.Fields(line); len(v) == 3 {
			pid, _ := strconv.Atoi(v[0])
			parent, _ := strconv.Atoi(v[1])
			group, _ := strconv.Atoi(v[2])
			table[pid] = entry{parent, group}
		}
	}
	ids := []int{syscall.Getpgrp()}
	for at := os.Getpid(); at > 1 && len(ids) < 1000; at = table[at].parent {
		ids = append(ids, at, table[at].group)
	}
	return ids
}
