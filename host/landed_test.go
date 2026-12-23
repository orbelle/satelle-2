package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const smallApplies = "[people]\nann = [\"owner\"]\n[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n"

var asFirst = Exception{As: engine.AsFirst, Reason: "a new factory"}

func newRuled(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	w.config(smallApplies)
	_, err := w.Apply(t.Context(), Caller{Actor: ann}, asFirst)
	must(t, err)
	return w
}

func (w *trial) config(more string) string {
	w.t.Helper()
	path := filepath.Join(w.Root, folder, configFile)
	write(w.t, path, read(w.t, w.Root, folder+"/"+configFile)+more)
	return w.hand("Configure")
}

func (w *trial) hand(message string) string {
	w.t.Helper()
	git(w.t, w.Root, "add", "--all")
	git(w.t, w.Root, "commit", "--quiet", "-m", message)
	return git(w.t, w.Root, "rev-parse", "HEAD")
}

func (w *trial) byHand(name string) string {
	w.t.Helper()
	write(w.t, filepath.Join(w.Root, folder, "skills", name+".md"), name+"\n")
	return w.hand("By hand: " + name)
}

func (w *trial) toDo(p place) {
	w.t.Helper()
	must(w.t, w.Book.Revise(p.id, w.revision(p.id), satelle))
	due, err := w.Book.Due()
	must(w.t, err)
	for _, a := range due {
		if a.Item == p.id && a.Kind == engine.KindCommand {
			must(w.t, w.Book.Do(a, satelle, worker))
			return
		}
	}
	w.t.Fatalf("%s has nothing to do: %+v", p.id, due)
}

func (w *trial) changed(id string, change func(dir string)) (p place, revision string) {
	w.t.Helper()
	p = w.story(id, "factory")
	change(p.dir)
	git(w.t, p.dir, "add", "--all")
	git(w.t, p.dir, "commit", "--quiet", "-m", "The work of "+id)
	w.toDo(p)
	return p, git(w.t, p.dir, "rev-parse", "HEAD")
}

func (w *trial) skilled(id string) (place, string) {
	w.t.Helper()
	return w.changed(id, func(dir string) { write(w.t, filepath.Join(dir, folder, "skills", id+".md"), id+"\n") })
}

func (w *trial) appliesFor(id string) (Applying, error) {
	return w.Apply(w.t.Context(), Caller{Actor: satelle, Inside: ofScript, Item: id, Proven: true}, Exception{})
}

func (w *trial) brought(id, commit string) {
	w.t.Helper()
	a, err := w.appliesFor(id)
	if err != nil || a.Already || a.Commit != commit {
		w.t.Fatalf("%s applies %+v and not %s: %v", id, a, commit, err)
	}
	if source, _ := w.source(); source != commit {
		w.t.Fatalf("%s is applied and not %s", source, commit)
	}
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		if got := applied.Brought[applied.Current]; got.Item != id || got.As != "" {
			w.t.Errorf("AC6: the ledger says that it was %s", got)
		}
	})
}

func TestAC1TheSettingNeedsTheFactorysOwnRepositoryAndSomebodyInBy(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.config(smallApplies)
	_, err := Check(w.Root)
	must(t, err)
	for want, change := range map[string][2]string{
		"apply.by is nobody, and people names nobody who is that":                      {`by = ["owner"]`, `by = ["nobody"]`},
		"whose path is \".\", which is the factory itself, and there are 0":            {"path = \".\"", "path = \"../factory\""},
		"whose path is \".\", which is the factory itself, and there are 2":            {"path = \"../child\"", "path = \"./\""},
		"the workflow that applies commits of the factory is \"gone\", which does not": {`workflow = "small"`, `workflow = "gone"`},
	} {
		w.edit(configFile, change[0], change[1])
		_, err := Check(w.Root)
		holds(t, err, want)
		w.edit(configFile, change[1], change[0])
	}
}

func TestAC2OnlyTheChangeThatTheStoryLandedIsApplied(t *testing.T) {
	t.Parallel()
	for name, land := range map[string][]string{
		"a merge":  {"merge", "--quiet", "--no-ff", "-m", "Merge", "satelle/sto_1"},
		"a squash": {"merge", "--quiet", "--squash", "satelle/sto_1"},
		"a rebase": {"cherry-pick", "satelle/sto_1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newRuled(t)
			w.skilled("sto_1")
			write(t, filepath.Join(w.Root, "README"), "another file\n")
			w.hand("No substrate")
			git(t, w.Root, land...)
			if name == "a squash" {
				w.hand("Squashed")
			}
			w.brought("sto_1", git(t, w.Root, "rev-parse", "HEAD"))
		})
	}
	t.Run("a fast-forward, and what came after it is left out", func(t *testing.T) {
		t.Parallel()
		w := newRuled(t)
		_, revision := w.skilled("sto_1")
		_, err := w.appliesFor("sto_1")
		holds(t, err, "does not hold what sto_1 changes in .satelle: bring it there first")
		git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.byHand("later")
		w.brought("sto_1", revision)
		if a, err := w.appliesFor("sto_1"); err != nil || !a.Already || a.Commit != revision {
			t.Errorf("AC2: a second try: %+v %v", a, err)
		}
		for as, want := range map[string]string{engine.AsFirst: "so this is not the first one", engine.AsRepair: "is not that person"} {
			by := Caller{Actor: satelle, Inside: ofScript, Item: "sto_1", Proven: true}
			_, err := w.Apply(t.Context(), by, Exception{As: as, Reason: "once more"})
			holds(t, err, want)
		}
	})
	t.Run("a commit by hand before it is refused until a story takes it back", func(t *testing.T) {
		t.Parallel()
		w := newRuled(t)
		w.byHand("sneaked")
		w.skilled("sto_1")
		git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		_, err := w.appliesFor("sto_1")
		for _, want := range []string{"By hand: sneaked", "The work of sto_1", "is taken back by a story that workflow small takes"} {
			holds(t, err, want)
		}
		w.changed("sto_2", func(dir string) { must(t, os.Remove(filepath.Join(dir, folder, "skills/sneaked.md"))) })
		git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_2")
		tip := git(t, w.Root, "rev-parse", "HEAD")
		w.brought("sto_1", tip)
		if a, err := w.appliesFor("sto_2"); err != nil || !a.Already || a.Commit != tip {
			t.Errorf("AC2: the story that took it back: %+v %v", a, err)
		}
	})
	t.Run("a story that only takes a commit by hand back", func(t *testing.T) {
		t.Parallel()
		w := newRuled(t)
		w.byHand("sneaked")
		_, revision := w.changed("sto_1", func(dir string) { must(t, os.Remove(filepath.Join(dir, folder, "skills/sneaked.md"))) })
		git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		w.brought("sto_1", revision)
	})
	t.Run("two stories that both landed", func(t *testing.T) {
		t.Parallel()
		w := newRuled(t)
		for _, id := range []string{"sto_1", "sto_2"} {
			w.skilled(id)
		}
		for _, id := range []string{"sto_1", "sto_2"} {
			git(t, w.Root, "merge", "--quiet", "--no-ff", "-m", "Merge "+id, "satelle/"+id)
		}
		_, err := w.appliesFor("sto_2")
		holds(t, err, "What another story landed is applied by that story first")
		w.brought("sto_1", git(t, w.Root, "rev-parse", "HEAD^"))
		w.brought("sto_2", git(t, w.Root, "rev-parse", "HEAD"))
	})
	t.Run("the caller must be a step for sure", func(t *testing.T) {
		t.Parallel()
		w := newRuled(t)
		w.skilled("sto_1")
		git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
		for _, by := range []Caller{{Actor: ann}, {Actor: satelle, Inside: ofScript, Item: "sto_1"}} {
			_, err := w.Apply(t.Context(), by, Exception{})
			holds(t, err, "only a step of a story in workflow small applies")
		}
	})
}

func TestAC3AStoryThatTakesTheSettingAwayIsDoneOnce(t *testing.T) {
	t.Parallel()
	w := newRuled(t)
	first, _ := w.source()
	_, revision := w.changed("sto_1", func(dir string) {
		path := filepath.Join(dir, folder, configFile)
		write(t, path, strings.Replace(read(t, dir, folder+"/"+configFile), "[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n", "", 1))
	})
	git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
	w.brought("sto_1", revision)
	git(t, w.Root, "checkout", "--quiet", "--detach", first)
	if a, err := w.appliesFor("sto_1"); err != nil || !a.Already || a.Commit != revision {
		t.Fatalf("AC3: a second try goes back to the commit with the setting: %+v %v", a, err)
	}
	git(t, w.Root, "checkout", "--quiet", "main")
	w.byHand("free")
	w.apply()
}

func TestAC4ARepairWorksWhenTheAppliedCommitCannotBeLoaded(t *testing.T) {
	t.Parallel()
	w := newRuled(t)
	source, _ := w.source()
	commit := w.byHand("mended")
	repair := Exception{As: engine.AsRepair, Reason: "it cannot be read"}
	_, err := w.Apply(t.Context(), Caller{Actor: ann}, repair)
	holds(t, err, "there is nothing to repair")
	must(t, os.Remove(filepath.Join(w.runtime("commits", source), configFile)))
	_, err = w.Apply(t.Context(), Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindAgent}}, repair)
	holds(t, err, "in person, and ann is not that person")
	_, err = w.Apply(t.Context(), Caller{Actor: ann}, repair)
	must(t, err)
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		got := applied.Brought[applied.Current]
		if applied.Sets[applied.Current].Source != commit || got.As != engine.AsRepair || got.Reason != repair.Reason || !strings.Contains(got.Cannot, "cannot load the applied commit") {
			t.Errorf("AC4: the ledger says that it was %s", got)
		}
	})
}

func TestAC5TheCommitIsOnTheNamedBranchAtTheRemote(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	bare := filepath.Join(t.TempDir(), "factory.git")
	git(t, w.Root, "clone", "--quiet", "--bare", w.Root, bare)
	git(t, w.Root, "remote", "add", "origin", bare)
	w.config(smallApplies)
	agent := Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindAgent}}
	_, err := w.Apply(t.Context(), agent, asFirst)
	holds(t, err, "in person, and ann is not that person")
	git(t, w.Root, "remote", "set-url", "origin", bare+".gone")
	_, err = w.Apply(t.Context(), agent, asFirst)
	holds(t, err, "in person, and ann is not that person")
	git(t, w.Root, "remote", "set-url", "origin", bare)
	_, err = w.Apply(t.Context(), Caller{Actor: ann}, asFirst)
	holds(t, err, "is not on branch main of the remote origin: bring it there first")
	git(t, w.Root, "push", "--quiet", "origin", "main")
	_, err = w.Apply(t.Context(), Caller{Actor: ann}, asFirst)
	must(t, err)

	p, revision := w.skilled("sto_1")
	git(t, w.Root, "merge", "--quiet", "--ff-only", "satelle/sto_1")
	_, err = w.appliesFor("sto_1")
	holds(t, err, "branch main of the remote origin does not hold what sto_1 changes")
	git(t, w.Root, "reset", "--quiet", "--hard", "HEAD~1")
	git(t, p.dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	w.brought("sto_1", revision)

	p = w.story("sto_2", "factory")
	git(t, p.dir, "pull", "--quiet", "--no-rebase", "--ff", "origin", "main")
	write(t, filepath.Join(p.dir, folder, "skills/two.md"), "two\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Two")
	w.toDo(p)
	git(t, p.dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	git(t, w.Root, "remote", "set-url", "origin", bare+".gone")
	var later NotNow
	if _, err = w.appliesFor("sto_2"); !errors.As(err, &later) {
		t.Fatalf("AC5: the remote does not answer, and it says %v", err)
	}
	git(t, w.Root, "remote", "set-url", "origin", bare)
	w.brought("sto_2", git(t, p.dir, "rev-parse", "HEAD"))

	git(t, w.Root, "remote", "rename", "origin", "elsewhere")
	w.skilled("sto_3")
	_, err = w.appliesFor("sto_3")
	holds(t, err, "has no git remote for branch main, and it has others")
}
