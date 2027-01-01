package hosttest

import (
	"cmp"
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

var Conductor = engine.Actor{Name: Ann.Name, Kind: Ann.Kind, Roles: []string{engine.Orchestrator}}

const JudgedDo = "[machine]\n[people]\nann = []\n[actions]\nfirst = \"orchestrator\"\ndealt = 2\n[actions.do]\nagent = \"reviewer\"\nskill = \"plan-review\"\nrefusals = 2\n"

func (w *Trial) NextOf(id string) engine.Action {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
	if i < 0 {
		w.T.Fatalf("nothing is due for %s: %+v", id, due)
	}
	return due[i]
}

func (w *Trial) Reported(id string, r engine.Report) engine.Action {
	w.T.Helper()
	a := w.NextOf(id)
	Must(w.T, w.Book.Do(a, factory.Satelle, factory.Worker))
	result := a.Answer("", "")
	result.Report = r
	result.Session = factory.NewUUID()
	Must(w.T, w.Book.Finish(result, factory.Satelle))
	return a
}

func (w *Trial) Given(a engine.Action) string {
	w.T.Helper()
	a.Session = cmp.Or(a.Session, factory.NewUUID())
	if r := w.Runner(w.Cold).Run(w.T.Context(), a); r.Verdict != engine.Passed {
		w.T.Fatalf("%+v", r)
	}
	return Read(w.T, w.SessionDir(a.Session), "prompt.md")
}
