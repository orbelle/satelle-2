package hosttest

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const SmallApplies = "[people]\nann = [\"owner\"]\n[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n"

var AsFirst = factory.Exception{As: engine.AsFirst, Reason: "a new factory"}

func NewRuled(t *testing.T) *Trial {
	t.Helper()
	w := NewSmall(t)
	w.ConfigWith(SmallApplies)
	_, err := w.Apply(t.Context(), factory.Caller{Actor: Ann}, AsFirst)
	Must(t, err)
	return w
}

func (w *Trial) ConfigWith(more string) string {
	w.T.Helper()
	path := filepath.Join(w.Root, factory.Folder, factory.ConfigFile)
	Write(w.T, path, Read(w.T, w.Root, factory.Folder+"/"+factory.ConfigFile)+more)
	return w.Hand("Configure")
}

func (w *Trial) Hand(message string) string {
	w.T.Helper()
	Git(w.T, w.Root, "add", "--all")
	Git(w.T, w.Root, "commit", "--quiet", "-m", message)
	return Git(w.T, w.Root, "rev-parse", "HEAD")
}

func (w *Trial) ByHand(name string) string {
	w.T.Helper()
	Write(w.T, filepath.Join(w.Root, factory.Folder, "skills", name+".md"), name+"\n")
	return w.Hand("By hand: " + name)
}

func (w *Trial) ToDo(p factory.Place) {
	w.T.Helper()
	Must(w.T, w.Book.Revise(p.ID, w.RevisionOf(p.ID), factory.Satelle))
	due, err := w.Book.Due()
	Must(w.T, err)
	for _, a := range due {
		if a.Item == p.ID && a.Kind == engine.KindCommand {
			Must(w.T, w.Book.Do(a, factory.Satelle, factory.Worker))
			return
		}
	}
	w.T.Fatalf("%s has nothing to do: %+v", p.ID, due)
}

func (w *Trial) Changed(id string, change func(dir string)) (p factory.Place, revision string) {
	w.T.Helper()
	p = w.Story(id, "factory")
	change(p.Dir)
	Git(w.T, p.Dir, "add", "--all")
	Git(w.T, p.Dir, "commit", "--quiet", "-m", "The work of "+id)
	w.ToDo(p)
	return p, Git(w.T, p.Dir, "rev-parse", "HEAD")
}

func (w *Trial) Skilled(id string) (factory.Place, string) {
	w.T.Helper()
	return w.Changed(id, func(dir string) { Write(w.T, filepath.Join(dir, factory.Folder, "skills", id+".md"), id+"\n") })
}

func (w *Trial) AppliesFor(id string) (factory.Applying, error) {
	return w.Apply(w.T.Context(), factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, Item: id, Proven: true}, factory.Exception{})
}

func (w *Trial) Brought(id, commit string) {
	w.T.Helper()
	a, err := w.AppliesFor(id)
	if err != nil || a.Already || a.Commit != commit {
		w.T.Fatalf("%s applies %+v and not %s: %v", id, a, commit, err)
	}
	if source, _ := w.Source(); source != commit {
		w.T.Fatalf("%s is applied and not %s", source, commit)
	}
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		if got := applied.Brought[applied.Current]; got.Item != id || got.As != "" {
			w.T.Errorf("AC6: the ledger says that it was %s", got)
		}
	})
}
