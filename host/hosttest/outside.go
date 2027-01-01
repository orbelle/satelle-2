package hosttest

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var (
	Writer = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}
	Eve    = engine.Origin{Source: "mail", Name: "eve"}
)

func (w *Trial) Message(id string, n uint64) engine.Message {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	i := slices.IndexFunc(it.Messages, func(m engine.Message) bool { return m.ID == n })
	if i < 0 {
		w.T.Fatalf("%s has no message %d", id, n)
	}
	return it.Messages[i]
}
