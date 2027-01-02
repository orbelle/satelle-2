//go:build perf

package host

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	keepsFor    = 5 * time.Minute
	takenOver   = 32
	holdsItsRun = "#!/bin/sh\nwhile :; do sleep 1; done\n"
)

func fullProcessors(t *testing.T) {
	t.Helper()
	for range runtime.NumCPU() * 5 / 2 {
		loop := exec.CommandContext(t.Context(), "sh", "-c", "while :; do :; done")
		must(t, loop.Start())
		t.Cleanup(func() { loop.Wait() })
	}
}

func (m *member) gitWaits(wait time.Duration) {
	m.t.Helper()
	real, err := exec.LookPath("git")
	must(m.t, err)
	bin := m.t.TempDir()
	write(m.t, filepath.Join(bin, "git"), fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'%s'*) sleep %g ;; esac\nexec '%s' \"$@\"\n", filepath.Dir(m.Root), wait.Seconds(), real))
	must(m.t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	m.t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func (m *member) raisedLongAgo(n int) (revisions map[string]string) {
	m.t.Helper()
	revisions = map[string]string{}
	book, err := engine.Open(m.store, "local", func() time.Time { return time.Now().Add(-query.Overdue - time.Minute) })
	must(m.t, err)
	for i := range n {
		id := fmt.Sprintf("sto_%d", i)
		must(m.t, book.Create(id, engine.Created{Title: id}, ann))
		must(m.t, m.Book.Follow())
		p, err := m.made(m.t.Context(), id)
		must(m.t, err)
		write(m.t, filepath.Join(p.dir, "paper"), id+"\n")
		made := m.revision(id)
		must(m.t, book.Revise(id, made, ann))
		must(m.t, m.sendFiles(m.t.Context(), p, made.ID))
		revisions[id] = made.ID
	}
	must(m.t, m.Book.Follow())
	return revisions
}

func TestAMachineThatBecomesPrimeWithFullProcessorsKeepsTheLead(t *testing.T) {
	wait, err := time.ParseDuration(cmp.Or(os.Getenv("TAKEOVER_GIT_WAIT"), "1s"))
	must(t, err)
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	write(t, filepath.Join(w.Root, folder, "scripts", "small"), holdsItsRun)
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
	w.published()
	a, b := s.pairOf(w)
	git(t, b.Root, "remote", "set-url", "origin", git(t, a.Root, "remote", "get-url", "origin"))
	revisions := a.raisedLongAgo(takenOver)
	a.serve()
	a.says("this machine is prime under number")
	a.sentAll()
	a.stop()
	fullProcessors(t)
	path := os.Getenv("PATH")
	if wait > 0 {
		b.gitWaits(wait)
	}
	b.serve()
	b.until("it is named prime", func() bool { at := b.at(); return at.led() })
	lead := s.lead()
	a.serve()
	a.says("(machine 2) is prime under number")
	for over := time.After(keepsFor); over != nil; {
		s.stillLeads(lead, b)
		select {
		case <-over:
			over = nil
		case <-time.After(time.Second):
		}
	}
	if !b.mayAct() {
		t.Errorf("it has not taken over:\n%s", b.said.String())
	}
	t.Setenv("PATH", path)
	if missing := b.filesMissing(t.Context(), slices.Collect(maps.Keys(revisions))); len(missing) != 0 {
		t.Errorf("neither it nor the git remote has the files of %v", missing)
	}
}
