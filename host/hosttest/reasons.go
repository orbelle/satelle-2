package hosttest

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
)

const GaveItBack = "it is passed over for now: "

func (w *Trial) ServesAlone() {
	w.T.Helper()
	w.CheckPasses()
	Must(w.T, w.NoteCheck())
	held, err := w.Lock()
	Must(w.T, err)
	w.T.Cleanup(func() { held.Close() })
}

func (w *Trial) BesideServe() work.Status {
	w.T.Helper()
	other, err := host.Open(w.Root)
	Must(w.T, err)
	defer other.Close()
	s, err := other.Status(w.T.Context())
	Must(w.T, err)
	return s
}

func (w *Trial) WaitsWith(when, id, want string) {
	w.T.Helper()
	s := w.BesideServe()
	if !slices.ContainsFunc(s.Waits, func(l factory.Line) bool { return l.Item == id && l.What == want }) {
		w.T.Errorf("%s %s does not wait with %q: %+v", when, id, want, s.Waits)
	}
}

func (w *Trial) WorksOn(id string) engine.Action {
	w.T.Helper()
	return w.DueOf(func(a engine.Action) bool { return a.Item == id && a.Works() })
}

func (w *Trial) GivesBackNow(a engine.Action, why string) {
	w.T.Helper()
	w.GivenBack(share.Refusal{Item: a.Item, Step: a.Step, Worker: w.Me()}, engine.Report{Lost: why})
	w.GoesAs("given back", a, "", GaveItBack+why)
}

func (w *Trial) AsksAbout(id string) engine.Action {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "asked"}, Ann))
	w.Recorded(id)
	ask := w.Begin(id, factory.Worker)
	Must(w.T, w.Book.Finish(ask.Answer(engine.Passed, ""), factory.Satelle))
	return w.DueOf(func(a engine.Action) bool { return a.Item == id && a.Kind == engine.KindCheck })
}
