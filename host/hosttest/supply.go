package hosttest

import (
	"bufio"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (m *Member) Hasten() {
	m.Supplied.Mu.Lock()
	defer m.Supplied.Mu.Unlock()
	m.Supplied.Next = m.Supplied.Next.Add(-factory.Rarest)
}

func (m *Member) Pause() time.Duration {
	m.Supplied.Mu.Lock()
	defer m.Supplied.Mu.Unlock()
	return m.Supplied.Pause
}

func (w *Trial) Again() string {
	w.T.Helper()
	Write(w.T, filepath.Join(w.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\necho it is still so\n")
	Git(w.T, w.Root, "commit", "--quiet", "--all", "-m", "Again")
	w.ApplyNow()
	return Git(w.T, w.Root, "rev-parse", "HEAD")
}

func (fl *Fleet) Frozen(m *Member) (bare string) {
	fl.T.Helper()
	bare = filepath.Join(fl.T.TempDir(), "factory.git")
	Git(fl.T, m.Root, "clone", "--quiet", "--bare", fl.Hosts[0].Root, bare)
	Git(fl.T, m.Root, "remote", "set-url", "origin", bare)
	return bare
}

func (fl *Fleet) Knows(reason string) {
	fl.T.Helper()
	a := fl.Hosts[0]
	a.Until("the prime knows that the other host cannot work", func() bool {
		return slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool {
			_, room := factory.Offered(h)
			return !h.This && !room && strings.Contains(h.Cannot(), reason)
		})
	})
}

func HoldsRefs(t *testing.T, dir string, changes ...string) (free func()) {
	t.Helper()
	other := exec.Command("git", "-C", dir, "update-ref", "--stdin")
	tell, err := other.StdinPipe()
	Must(t, err)
	heard, err := other.StdoutPipe()
	Must(t, err)
	Must(t, other.Start())
	end := sync.OnceValue(func() error {
		tell.Close()
		return other.Wait()
	})
	t.Cleanup(func() { end() })
	fmt.Fprintf(tell, "start\n%s\nprepare\n", strings.Join(changes, "\n"))
	for answers := bufio.NewScanner(heard); answers.Text() != "prepare: ok"; {
		if !answers.Scan() {
			t.Fatal("the other git does not hold the refs")
		}
	}
	return func() {
		t.Helper()
		Must(t, end())
	}
}
