package hosttest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

const gatedFlow = `name = "gated"
start = "first"
[steps.first]
gates = [["left", "right"]]
pass = "last"
[steps.last]
end = true
[gates.left]
command = "small"
[gates.right]
command = "small"
[workflows]
default = "gated"
`

func NewGated(t *testing.T) *Trial {
	t.Helper()
	w := NewTrial(t)
	flows := filepath.Join(w.Root, factory.Folder, "workflows")
	Must(t, os.RemoveAll(flows))
	Write(t, filepath.Join(flows, "gated.toml"), gatedFlow)
	Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\n")
	Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "small"), 0o755))
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Gates")
	w.ApplyNow()
	return w
}

func (w *Trial) Gated(id, by string, most int) {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, Ann))
	Must(w.T, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
	due, err := w.Book.Due()
	Must(w.T, err)
	gates := slices.DeleteFunc(due, func(a engine.Action) bool { return a.Item != id })
	if len(gates) < most {
		w.T.Fatalf("%d gates of %s are due: %+v", len(gates), id, due)
	}
	for _, a := range gates[:most] {
		Must(w.T, w.Book.Do(a, factory.Satelle, by))
	}
}

func (w *Trial) Lives(v *host.LiveView) work.Live {
	w.T.Helper()
	l, err := v.Read(w.T.Context(), 5)
	Must(w.T, err)
	return l
}

func (w *Trial) LiveView() *host.LiveView {
	w.T.Helper()
	v := host.OpenLive(w.Root, w.T.TempDir())
	w.T.Cleanup(func() { v.Close() })
	return v
}

func (w *Trial) Brings(id string, steps ...string) {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: "Title of " + id, Repository: "child"}, Ann))
	Must(w.T, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
	for _, step := range steps {
		Must(w.T, w.Book.Move(id, step, "", "it is so", Ann))
	}
}

func (w *Trial) DueOf(fits func(a engine.Action) bool) engine.Action {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, fits)
	if i < 0 {
		w.T.Fatalf("what is looked for is not due: %+v", due)
	}
	return due[i]
}

func (w *Trial) Begins(id string) {
	w.T.Helper()
	a := w.DueOf(func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait })
	Must(w.T, w.Book.Do(a, factory.Satelle, factory.Worker))
}

func (w *Trial) Passes(id string) {
	w.T.Helper()
	w.Begins(id)
	under := w.Book.Begun(func(a engine.Action) bool { return a.Item == id })
	Must(w.T, w.Book.Finish(under[0].Answer(engine.Passed, ""), factory.Satelle))
}
