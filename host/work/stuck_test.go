package work_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestStatusNamesTheMachineAndTheRepositoryWhereGitFailsUntilItIsMended(t *testing.T) {
	testutil.Beside(t)
	t.Run("of two machines", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
		a, b := fl.Hosts[0], fl.Hosts[1]
		fl.Ready()
		mend := b.Breaks()
		names := func() bool {
			now, err := a.Status(t.Context())
			hosttest.Must(t, err)
			return slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool {
				return h.ID == 2 && slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool {
					return l.What == "repository child" && strings.Contains(l.Why, "failed to read")
				})
			})
		}
		a.Until("status names the second machine, the repository and the words of git", names)
		a.RaiseAt("sto_1")
		a.Until("the first machine works on the story", func() bool { return a.Runs("sto_1") == "host 1" })
		a.RaiseAt("sto_2")
		a.Until("the second story waits, because the second machine lacks the repository", func() bool {
			o, _ := a.ObstacleOf("sto_2")
			return strings.Contains(o.Why, "m2: it has not got repository child: ") && strings.Contains(o.Why, "failed to read")
		})
		mend()
		a.Until("status names it no longer", func() bool { return !names() })
		a.Until("the second machine is given work again", func() bool { return a.Runs("sto_2") == "host 2" })
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
		}
		a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") })
	})
	t.Run("of a machine that works alone", func(t *testing.T) {
		testutil.Beside(t)
		m := hosttest.Alone(t, nil)
		mend := m.Breaks()
		m.ServeNow()
		m.Lacking("repository child: git worktree in " + m.Child + ": fatal: failed to read")
		m.RaiseAt("sto_1")
		m.Waits("sto_1", factory.Nobody+"it has not got repository child: ", "fatal: failed to read")
		mend()
		m.LacksNothing()
		m.Until("the story ends once git works", func() bool { return m.Ended("sto_1") })
	})
}

func TestAWorktreeThatGitRefusesIsNamedInStatusAndKeepsNoOtherRepositoryWaiting(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, nil)
	hosttest.Git(t, m.Child, "branch", "satelle")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Lacking("a worktree of sto_1 in repository child: git branch in " + m.Child + ": fatal: cannot lock ref")
	hosttest.Must(t, m.Book.Create("sto_2", engine.Created{Title: "two", Repository: "factory"}, hosttest.Ann))
	m.Until("the story of the other repository ends", func() bool { return m.Ended("sto_2") })
	if m.Ended("sto_1") {
		t.Error("a story ended without a worktree")
	}
	hosttest.Git(t, m.Child, "branch", "--delete", "satelle")
	m.LacksNothing()
	m.Until("the story ends once git makes its worktree", func() bool { return m.Ended("sto_1") })
}
