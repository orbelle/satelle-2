package hosttest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
)

const (
	Takes = "#!/bin/sh\ntest \"$*\" = \"version --takes\" && echo 1 2 || echo satelle 2.9.2\n"
	Works = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	Coder = "[agents.coder]\nprogram = \"claude\"\nmodel = \"coder\"\nfamily = \"one\"\nlimit = \"5m\"\n"
)

func Alone(t *testing.T, files map[string]string) *Member {
	t.Helper()
	w := NewSmall(t)
	w.Put(files)
	return &Member{Trial: w, Stop: func() {}}
}

func (w *Trial) Put(files map[string]string) {
	w.T.Helper()
	for name, text := range files {
		path := filepath.Join(w.Root, factory.Folder, name)
		Write(w.T, path, text)
		if strings.HasPrefix(name, "scripts/") {
			Must(w.T, os.Chmod(path, 0o755))
		}
	}
	Git(w.T, w.Root, "add", "--all")
	Git(w.T, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Put")
	w.ApplyNow()
}

func AgentWork(more ...string) map[string]string {
	files := map[string]string{"workflows/small.toml": Works, "skills/do.md": "Do it.\n", factory.AgentsFile: Coder}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	return files
}

func (w *Trial) Paused(id string) (goOn func()) {
	w.T.Helper()
	file := filepath.Join(os.Getenv("STAGE"), "pause-"+id)
	Write(w.T, file, "")
	earlier.Store(id, len(allBegan(id)))
	w.T.Cleanup(func() { os.Remove(file) })
	return func() { Must(w.T, os.Remove(file)) }
}

var earlier sync.Map

func Began(id string) []int {
	n, _ := earlier.LoadOrStore(id, 0)
	return allBegan(id)[n.(int):]
}

func allBegan(id string) (pids []int) {
	data, _ := os.ReadFile(filepath.Join(os.Getenv("STAGE"), "notes"))
	for line := range strings.Lines(string(data)) {
		pid := 0
		if n, _ := fmt.Sscanf(line, "begin "+id+" claude %d", &pid); n == 1 {
			pids = append(pids, pid)
		}
	}
	return pids
}

func Dead(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	_, state, _ := strings.Cut(string(data), ") ")
	return err != nil || strings.HasPrefix(state, "Z")
}

func (m *Member) AtWork(id string) (pid int) {
	m.T.Helper()
	n := len(Began(id))
	m.Until("an agent works on "+id, func() bool { return len(Began(id)) != 0 })
	return Began(id)[max(n, 1)-1]
}

func (m *Member) LeavesFor(what string) error {
	m.T.Helper()
	var err error
	m.Until(what, func() bool {
		select {
		case err = <-m.over:
			return true
		default:
			return false
		}
	})
	return err
}

func (m *Member) HandsOver() factory.Handover {
	m.T.Helper()
	m.Replace()
	if err := m.LeavesFor("serve goes on as the new program"); !errors.As(err, new(lead.Replaced)) {
		m.T.Fatalf("serve ended with %v\n%s", err, m.Said.String())
	}
	return m.handed()
}

func (m *Member) handed() (r factory.Handover) {
	m.T.Helper()
	Must(m.T, json.Unmarshal([]byte(Read(m.T, m.Runtime(), factory.HandedFile)), &r))
	return r
}

func (m *Member) Rewrite(r factory.Handover) {
	m.T.Helper()
	data, err := json.Marshal(r)
	Must(m.T, err)
	Must(m.T, factory.WriteSynced(m.Runtime(factory.HandedFile), data))
}

func (m *Member) Once(id string) {
	m.T.Helper()
	m.Until(id+" ends", func() bool { return m.Ended(id) })
	if n := m.Trial.Counts(id); m.Starts(id, "first") != 1 || n[engine.OpLapsed] != 0 {
		m.T.Errorf("the first step of %s was started %d times, and the record is %v\n%s", id, m.Starts(id, "first"), n, m.Said.String())
	}
}

func (fl *Fleet) Able(agent string) {
	fl.T.Helper()
	fl.Ready()
	fl.Hosts[0].Until("every host has agent "+agent, func() bool {
		return !slices.ContainsFunc(fl.Hosts[0].Role.Known(), func(h cloud.Host) bool {
			o, ok := fl.Hosts[0].OfferOf(h)
			return !ok || !slices.Contains(o.Has, factory.AgentOf(agent))
		})
	})
}

func (m *Member) NothingIsLeft(pid int) {
	m.T.Helper()
	if !Dead(pid) || (factory.Group{ID: pid}).Alive() {
		m.T.Errorf("process %d is left\n%s", pid, m.Said.String())
	}
	if factory.Exists(m.Runtime(factory.HandedFile)) {
		m.T.Error("the record of the change is still there")
	}
}
