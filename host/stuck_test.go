package host

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) breaks() (mend func()) {
	w.t.Helper()
	git(w.t, w.child, "worktree", "add", "--quiet", "-b", "mine", filepath.Join(filepath.Dir(w.child), "mine"))
	common := filepath.Join(w.child, ".git", "worktrees", "mine", "commondir")
	write(w.t, common, "")
	return func() { write(w.t, common, "../..\n") }
}

func (m *member) lacksNothing() {
	m.t.Helper()
	m.until("status names no lack", func() bool {
		now, err := m.Status(m.t.Context())
		must(m.t, err)
		return len(now.Lacks)+len(now.Unpassed) == 0
	})
}

func TestStatusNamesTheMachineAndTheRepositoryWhereGitFailsUntilItIsMended(t *testing.T) {
	t.Parallel()
	t.Run("of two machines", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			mend := b.breaks()
			names := func() bool {
				now, err := a.Status(t.Context())
				must(t, err)
				return slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool {
					return h.ID == 2 && slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool {
						return l.What == "repository child" && strings.Contains(l.Why, "failed to read")
					})
				})
			}
			a.until("status names the second machine, the repository and the words of git", names)
			a.raise("sto_1")
			a.until("the first machine works on the story", func() bool { return a.runs("sto_1") == "host 1" })
			a.raise("sto_2")
			a.until("the second story waits, because the second machine lacks the repository", func() bool {
				o, _ := a.obstacleOf("sto_2")
				return strings.Contains(o.why, "m2: it has not got repository child: ") && strings.Contains(o.why, "failed to read")
			})
			mend()
			a.until("status names it no longer", func() bool { return !names() })
			a.until("the second machine is given work again", func() bool { return a.runs("sto_2") == "host 2" })
			for _, id := range []string{"sto_1", "sto_2"} {
				write(t, filepath.Join(fl.stage, "open-"+id), "")
			}
			a.until("both end", func() bool { return a.ended("sto_1") && a.ended("sto_2") })
		})
	})
	t.Run("of a machine that works alone", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			m := alone(t, nil)
			mend := m.breaks()
			m.serve()
			m.lacking("repository child: git worktree in " + m.child + ": fatal: failed to read")
			m.raise("sto_1")
			m.waits("sto_1", nobody+"it has not got repository child: ", "fatal: failed to read")
			mend()
			m.lacksNothing()
			m.until("the story ends once git works", func() bool { return m.ended("sto_1") })
		})
	})
}

func TestAWorktreeThatGitRefusesIsNamedInStatusAndKeepsNoOtherRepositoryWaiting(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, nil)
		git(t, m.child, "branch", "satelle")
		m.serve()
		m.raise("sto_1")
		m.lacking("a worktree of sto_1 in repository child: git branch in " + m.child + ": fatal: cannot lock ref")
		must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory"}, ann))
		m.until("the story of the other repository ends", func() bool { return m.ended("sto_2") })
		if m.ended("sto_1") {
			t.Error("a story ended without a worktree")
		}
		git(t, m.child, "branch", "--delete", "satelle")
		m.lacksNothing()
		m.until("the story ends once git makes its worktree", func() bool { return m.ended("sto_1") })
	})
}

func (w *trial) halts() (halted func() bool, goOn func()) {
	w.t.Helper()
	at := w.t.TempDir()
	stop, reached := filepath.Join(at, "stop"), filepath.Join(at, "reached")
	write(w.t, stop, "")
	write(w.t, filepath.Join(w.child, ".git", "info", "attributes"), "check.sh filter=halts\n")
	git(w.t, w.child, "config", "filter.halts.smudge", "touch '"+reached+"'; while [ -e '"+stop+"' ]; do sleep 0.05; done; cat")
	return func() bool { return exists(reached) }, func() { must(w.t, os.Remove(stop)) }
}
