package hosttest

import (
	"encoding/json"
	"fmt"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Paces() (found []engine.Pace) {
	w.T.Helper()
	events, err := w.Log("")
	Must(w.T, err)
	for _, e := range events {
		if e.Operation == engine.OpParallel {
			var p engine.Pace
			Must(w.T, json.Unmarshal([]byte(e.Evidence), &p))
			found = append(found, p)
		}
	}
	return found
}

func (w *Trial) Parallel(from, to string) {
	w.T.Helper()
	w.Edit(factory.ConfigFile, from, to)
	Git(w.T, w.Root, "commit", "--quiet", "--all", "-m", "Set the hard limit")
	w.ApplyNow()
}

func (w *Trial) Pace() (p engine.Pace) {
	w.T.Helper()
	Must(w.T, w.NotePace(w.T.Context()))
	w.Book.View(func(_ engine.Applied, state engine.State) { p = state.Pace })
	return p
}

func (w *Trial) ThreeMachines(this int, work, home factory.Offer) {
	w.T.Helper()
	w.Gauge.Last = &cloud.Load{Number: this, Most: 24, Why: "it is hot"}
	hosts := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}}
	for i, o := range []factory.Offer{work, home} {
		o.Has = []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
		for _, need := range o.Has {
			w.HoldsAll(need)
		}
		text, err := OfferText(o)
		Must(w.T, err)
		hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: []string{"work", "home"}[i], Serves: true, Offer: text})
	}
	w.Role.Know(hosts)
}

func (w *Trial) ReadyItems(n int) {
	w.T.Helper()
	for i := range n {
		id := fmt.Sprintf("sto_%d", i+1)
		Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, Ann))
		Must(w.T, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
		w.Pushes(id, "made")
	}
}
