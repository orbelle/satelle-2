package factory_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTheSettingNeedsTheFactorysOwnRepositoryAndSomebodyInBy(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ConfigWith(hosttest.SmallApplies)
	_, err := factory.Check(w.Root)
	hosttest.Must(t, err)
	for want, change := range map[string][2]string{
		"apply.by is nobody, and people names nobody who is that":                      {`by = ["owner"]`, `by = ["nobody"]`},
		"whose path is \".\", which is the factory itself, and there are 0":            {"path = \".\"", "path = \"../factory\""},
		"whose path is \".\", which is the factory itself, and there are 2":            {"path = \"../child\"", "path = \"./\""},
		"the workflow that applies commits of the factory is \"gone\", which does not": {`workflow = "small"`, `workflow = "gone"`},
	} {
		w.Edit(factory.ConfigFile, change[0], change[1])
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
		w.Edit(factory.ConfigFile, change[1], change[0])
	}
}

func TestOnlyTheChangeThatTheStoryLandedIsApplied(t *testing.T) {
	testutil.Beside(t)
	for name, land := range map[string][]string{
		"a merge":  {"merge", "--quiet", "--no-ff", "-m", "Merge", "satelle/sto_1"},
		"a squash": {"merge", "--quiet", "--squash", "satelle/sto_1"},
		"a rebase": {"cherry-pick", "satelle/sto_1"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewRuled(t)
			w.Skilled("sto_1")
			hosttest.Write(t, filepath.Join(w.Root, "README"), "another file\n")
			w.Hand("No substrate")
			hosttest.Git(t, w.Root, land...)
			if name == "a squash" {
				w.Hand("Squashed")
			}
			w.Brought("sto_1", hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
		})
	}
	t.Run("a fast-forward, and what came after it is left out", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewRuled(t)
		_, revision := w.Skilled("sto_1")
		_, err := w.AppliesFor("sto_1")
		hosttest.Holds(t, err, "does not hold what sto_1 changes in .satelle: bring it there first")
		hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.ByHand("later")
		w.Brought("sto_1", revision)
		if a, err := w.AppliesFor("sto_1"); err != nil || !a.Already || a.Commit != revision {
			t.Errorf("AC2: a second try: %+v %v", a, err)
		}
		for as, want := range map[string]string{engine.AsFirst: "so this is not the first one", engine.AsRepair: "is not that person"} {
			by := factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, Item: "sto_1", Proven: true}
			_, err := w.Apply(t.Context(), by, factory.Exception{As: as, Reason: "once more"})
			hosttest.Holds(t, err, want)
		}
	})
	t.Run("a commit by hand before it is refused until a story takes it back", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewRuled(t)
		w.ByHand("sneaked")
		w.Skilled("sto_1")
		hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		_, err := w.AppliesFor("sto_1")
		for _, want := range []string{"By hand: sneaked", "The work of sto_1", "is taken back by a story that workflow small takes"} {
			hosttest.Holds(t, err, want)
		}
		w.Changed("sto_2", func(dir string) { hosttest.Must(t, os.Remove(filepath.Join(dir, factory.Folder, "skills/sneaked.md"))) })
		hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_2")
		tip := hosttest.Git(t, w.Root, "rev-parse", "HEAD")
		w.Brought("sto_1", tip)
		if a, err := w.AppliesFor("sto_2"); err != nil || !a.Already || a.Commit != tip {
			t.Errorf("AC2: the story that took it back: %+v %v", a, err)
		}
	})
	t.Run("a story that only takes a commit by hand back", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewRuled(t)
		w.ByHand("sneaked")
		_, revision := w.Changed("sto_1", func(dir string) { hosttest.Must(t, os.Remove(filepath.Join(dir, factory.Folder, "skills/sneaked.md"))) })
		hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.Brought("sto_1", revision)
	})
	t.Run("two stories that both landed", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewRuled(t)
		for _, id := range []string{"sto_1", "sto_2"} {
			w.Skilled(id)
		}
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Git(t, w.Root, "merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
		}
		_, err := w.AppliesFor("sto_2")
		hosttest.Holds(t, err, "What another story landed is applied by that story first")
		w.Brought("sto_1", hosttest.Git(t, w.Root, "rev-parse", "HEAD^"))
		w.Brought("sto_2", hosttest.Git(t, w.Root, "rev-parse", "HEAD"))
	})
	t.Run("the caller must be a step for sure", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewRuled(t)
		w.Skilled("sto_1")
		hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		for _, by := range []factory.Caller{{Actor: hosttest.Ann}, {Actor: factory.Satelle, Inside: factory.OfScript, Item: "sto_1"}} {
			_, err := w.Apply(t.Context(), by, factory.Exception{})
			hosttest.Holds(t, err, "only a step of a story in workflow small applies")
		}
	})
}

func TestAStoryThatTakesTheSettingAwayIsDoneOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewRuled(t)
	first, _ := w.Source()
	_, revision := w.Changed("sto_1", func(dir string) {
		path := filepath.Join(dir, factory.Folder, factory.ConfigFile)
		hosttest.Write(t, path, strings.Replace(hosttest.Read(t, dir, factory.Folder+"/"+factory.ConfigFile), "[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n", "", 1))
	})
	hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
	w.Brought("sto_1", revision)
	hosttest.Git(t, w.Root, "checkout", "--quiet", "--detach", first)
	if a, err := w.AppliesFor("sto_1"); err != nil || !a.Already || a.Commit != revision {
		t.Fatalf("AC3: a second try goes back to the commit with the setting: %+v %v", a, err)
	}
	hosttest.Git(t, w.Root, "checkout", "--quiet", "main")
	w.ByHand("free")
	w.ApplyNow()
}

func TestARepairWorksWhenTheAppliedCommitCannotBeLoaded(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewRuled(t)
	source, _ := w.Source()
	commit := w.ByHand("mended")
	repair := factory.Exception{As: engine.AsRepair, Reason: "it cannot be read"}
	_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, repair)
	hosttest.Holds(t, err, "there is nothing to repair")
	hosttest.Must(t, os.Remove(filepath.Join(w.Runtime("commits", source), factory.ConfigFile)))
	_, err = w.Apply(t.Context(), factory.Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindAgent}}, repair)
	hosttest.Holds(t, err, "in person, and ann is not that person")
	_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, repair)
	hosttest.Must(t, err)
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		got := applied.Brought[applied.Current]
		if applied.Sets[applied.Current].Source != commit || got.As != engine.AsRepair || got.Reason != repair.Reason || !strings.Contains(got.Cannot, "cannot load the applied commit") {
			t.Errorf("AC4: the ledger says that it was %s", got)
		}
	})
}

func TestTheCommitIsOnTheNamedBranchAtTheRemote(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	bare := filepath.Join(t.TempDir(), "factory.git")
	hosttest.Git(t, w.Root, "clone", "--quiet", "--bare", w.Root, bare)
	hosttest.Git(t, w.Root, "remote", "add", "origin", bare)
	w.ConfigWith(hosttest.SmallApplies)
	agent := factory.Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindAgent}}
	_, err := w.Apply(t.Context(), agent, hosttest.AsFirst)
	hosttest.Holds(t, err, "in person, and ann is not that person")
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare+".gone")
	_, err = w.Apply(t.Context(), agent, hosttest.AsFirst)
	hosttest.Holds(t, err, "in person, and ann is not that person")
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare)
	_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, hosttest.AsFirst)
	hosttest.Holds(t, err, "is not on branch main of the remote origin: bring it there first")
	hosttest.Git(t, w.Root, "push", "--quiet", "origin", "main")
	_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, hosttest.AsFirst)
	hosttest.Must(t, err)

	p, revision := w.Skilled("sto_1")
	hosttest.Git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
	_, err = w.AppliesFor("sto_1")
	hosttest.Holds(t, err, "branch main of the remote origin does not hold what sto_1 changes")
	hosttest.Git(t, w.Root, "reset", "--quiet", "--hard", "HEAD~1")
	hosttest.Git(t, p.Dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	w.Brought("sto_1", revision)

	p = w.Story("sto_2", "factory")
	hosttest.Git(t, p.Dir, "pull", "--quiet", "--no-rebase", "--ff", "origin", "main")
	hosttest.Write(t, filepath.Join(p.Dir, factory.Folder, "skills/two.md"), "two\n")
	hosttest.Git(t, p.Dir, "add", "--all")
	hosttest.Git(t, p.Dir, "commit", "--quiet", "-m", "Two")
	w.ToDo(p)
	hosttest.Git(t, p.Dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare+".gone")
	var later factory.NotNow
	if _, err = w.AppliesFor("sto_2"); !errors.As(err, &later) {
		t.Fatalf("AC5: the remote does not answer, and it says %v", err)
	}
	hosttest.Git(t, w.Root, "remote", "set-url", "origin", bare)
	w.Brought("sto_2", hosttest.Git(t, p.Dir, "rev-parse", "HEAD"))

	hosttest.Git(t, w.Root, "remote", "rename", "origin", "elsewhere")
	w.Skilled("sto_3")
	_, err = w.AppliesFor("sto_3")
	hosttest.Holds(t, err, "has no git remote for branch main, and it has others")
}
