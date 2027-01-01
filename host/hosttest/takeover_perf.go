//go:build perf

package hosttest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func (m *Member) GitWaits(wait time.Duration) {
	m.T.Helper()
	real, err := exec.LookPath("git")
	Must(m.T, err)
	bin := m.T.TempDir()
	Write(m.T, filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'%s'*) sleep %g ;; esac\nexec '%s' \"$@\"\n", filepath.Dir(m.Root), wait.Seconds(), real))
	Must(m.T, os.Chmod(filepath.Join(bin, "git"), 0o755))
	m.T.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func (m *Member) RaisedLongAgo(n int) (revisions map[string]string) {
	m.T.Helper()
	revisions = map[string]string{}
	book, err := engine.Open(m.Store, "local", func() time.Time { return time.Now().Add(-query.Overdue - time.Minute) })
	Must(m.T, err)
	for i := range n {
		id := fmt.Sprintf("sto_%d", i)
		Must(m.T, book.Create(id, engine.Created{Title: id}, Ann))
		Must(m.T, m.Book.Follow())
		p, err := m.Made(m.T.Context(), id)
		Must(m.T, err)
		Write(m.T, filepath.Join(p.Dir, "paper"), id+"\n")
		made := m.RevisionOf(id)
		Must(m.T, book.Revise(id, made, Ann))
		Must(m.T, m.SendFiles(m.T.Context(), p, made.ID))
		revisions[id] = made.ID
	}
	Must(m.T, m.Book.Follow())
	return revisions
}
