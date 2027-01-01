package hosttest

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const ApartGates = "[gates.left]\ncommand = \"left\"\napart = true\n[gates.right]\ncommand = \"right\"\napart = true\n[gates.third]\ncommand = \"third\"\napart = true\n[gates.usual]\ncommand = \"usual\"\n"

func ApartFlow(gates string) map[string]string {
	return map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/gates.toml": ApartGates,
		"scripts/left":         "#!/bin/sh\n",
		"scripts/right":        "#!/bin/sh\n",
		"scripts/third":        "#!/bin/sh\n",
		"scripts/usual":        "#!/bin/sh\n",
	}
}

func (w *Trial) WithRevision(id string) {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Revision: engine.Revision{ID: "r1"}}, Ann))
	w.Pushes(id, "r1")
}

func (m *Member) Results(id string) int {
	m.T.Helper()
	it, err := m.Item(id)
	Must(m.T, err)
	return len(it.Results)
}

func (w *Trial) Gate(id, name string) engine.Action {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Gate == name })
	if i < 0 {
		w.T.Fatalf("gate %s of %s is not due: %+v", name, id, due)
	}
	return due[i]
}

func (w *Trial) BeginGate(id, name, who string) engine.Action {
	w.T.Helper()
	a := w.Gate(id, name)
	Must(w.T, w.Book.Do(a, factory.Satelle, who))
	return a
}
