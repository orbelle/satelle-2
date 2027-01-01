package hosttest

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
)

func (m *Member) AsidesOf() (found []share.SetAside) {
	m.T.Helper()
	for _, e := range m.Events0() {
		if e.Operation == factory.OpAside {
			var said share.SetAside
			Must(m.T, json.Unmarshal([]byte(e.Evidence), &said))
			found = append(found, said)
		}
	}
	return found
}

func (w *Trial) Finish(id string, kind engine.Kind, revision string) {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind == kind })
	if i < 0 {
		w.T.Fatalf("no %s is due for %s: %+v", kind, id, due)
	}
	Must(w.T, w.Book.Do(due[i], factory.Satelle, factory.Worker))
	r := due[i].Answer(engine.Passed, "")
	if revision != "" {
		r.After = &engine.Revision{ID: revision}
	}
	Must(w.T, w.Book.Finish(r, factory.Satelle))
}

func (fl *Fleet) EndsAside(keeps bool) (a, b *Member) {
	fl.T.Helper()
	a, b = fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	a.SentAll()
	fl.CutsOffPrime(a)
	if keeps {
		Git(fl.T, a.Child, "remote", "set-url", "--push", "origin", fl.Bare+".gone")
	}
	a.Opens("sto_1")
	fl.EndsCutOff(a, "sto_1")
	fl.NamesAnother(b)
	b.Cut.Store(true)
	a.Cut.Store(false)
	a.Until("its events are set aside", func() bool { return a.AsideCount() == 1 })
	return a, b
}

func (w *Trial) LostAfter(common int) []factory.Outcome {
	w.T.Helper()
	all, err := w.Store.Read(0)
	Must(w.T, err)
	found, _, err := factory.Outcomes(all[:common], all[common:], "host 1")
	Must(w.T, err)
	return found
}

func (w *Trial) Newest() int {
	w.T.Helper()
	last, err := w.Store.Last()
	Must(w.T, err)
	return int(last)
}

func NewRouted(t *testing.T) *Trial {
	t.Helper()
	w := NewSmall(t)
	Write(t, w.Root+"/"+factory.Folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n[[route]]\nfrom = [\"first\"]\nto = \"last\"\ngates = [\"seen\", \"owner\"]\n")
	Write(t, w.Root+"/"+factory.Folder+"/workflows/rules.toml", "[gates.seen]\ncommand = \"small\"\n[gates.owner]\nperson = \"owner\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Routed")
	w.ApplyNow()
	Must(t, w.Book.Create("sto_1", engine.Created{Title: "sto_1", Repository: "child"}, Ann))
	Must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r1"}, factory.Satelle))
	return w
}

func (w *Trial) RequestAction() uint64 {
	w.T.Helper()
	Must(w.T, w.Book.Move("sto_1", "last", "", "it is done", Ann))
	it, err := w.Item("sto_1")
	Must(w.T, err)
	return it.Request.Event()
}
