package hosttest

import (
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (m *Member) Brings(id string, tags ...string) {
	m.T.Helper()
	Must(m.T, m.Book.Create(id, engine.Created{Title: "title of " + id, Repository: "child", Tags: tags}, Ann))
}

func (w *Trial) ItemStep(id string) string {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	return it.Step
}

func (w *Trial) MoveOn(id string) {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	for _, a := range due {
		if a.Item == id && a.Kind == engine.KindMove {
			Must(w.T, w.Book.Do(a, factory.Satelle, ""))
		}
	}
}

const Rushed = "[workflows]\nurgent = 1\n[[workflows.rule]]\ntag = \"now\"\nworkflow = \"small\"\nurgent = true\n[[workflows.rule]]\nworkflow = \"small\"\n"
