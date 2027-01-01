package hosttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Hands(dir, name string, at time.Time) (commit string) {
	w.T.Helper()
	Write(w.T, filepath.Join(dir, name), name+"\n")
	Git(w.T, dir, "add", "--all")
	cmd := exec.Command("git", "-C", dir, "-c", "user.name=Mal", "commit", "--quiet", "-m", "By hand: "+name)
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339), "GIT_AUTHOR_DATE="+at.Format(time.RFC3339))
	if out, err := cmd.CombinedOutput(); err != nil {
		w.T.Fatalf("%v\n%s", err, out)
	}
	return Git(w.T, dir, "rev-parse", "HEAD")
}

func (w *Trial) Raised(id, repository, workflow string) factory.Place {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: repository, Workflow: workflow}, Ann))
	p, err := w.Made(w.T.Context(), id)
	Must(w.T, err)
	return p
}

func (w *Trial) AtIt(id string) (p factory.Place, done func()) {
	w.T.Helper()
	w.Recorded(id)
	a := w.Begin(id, factory.Worker)
	p, err := w.Made(w.T.Context(), id)
	Must(w.T, err)
	return p, func() {
		w.T.Helper()
		r := w.RevisionOf(id)
		result := a.Answer(engine.Passed, "")
		result.After = &r
		Must(w.T, w.Book.Finish(result, factory.Satelle))
	}
}

func (w *Trial) Built(id, workflow, name string) (revision string) {
	w.T.Helper()
	w.Raised(id, "child", workflow)
	p, done := w.AtIt(id)
	revision = w.Commit(p, name)
	done()
	return revision
}

func (w *Trial) LooksAt() (said []string) {
	w.T.Helper()
	Must(w.T, w.Compare(w.T.Context(), func(s string) { said = append(said, s) }))
	return said
}

func (w *Trial) Strays() (list []engine.Stray) {
	w.Book.View(func(_ engine.Applied, state engine.State) { list = state.Strays() })
	return list
}

func (w *Trial) RecordedAre(when string, want ...string) {
	w.T.Helper()
	if said := w.LooksAt(); len(said) != 0 {
		w.T.Errorf("%s it says %q", when, said)
	}
	var got []string
	for _, s := range w.Strays() {
		got = append(got, s.Subject)
	}
	if !slices.Equal(got, want) {
		w.T.Fatalf("%s these are recorded: %q, and not %q\n%s", when, got, want, Git(w.T, w.Child, "log", "--graph", "--all", "--format=%h %s %d"))
	}
}

func (w *Trial) OnChild(args ...string) { w.T.Helper(); Git(w.T, w.Child, args...) }
