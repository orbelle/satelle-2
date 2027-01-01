package hosttest

import (
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

var Lead = engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}

func (w *Trial) ChangesTo(by engine.Actor, machine string, pairs ...string) error {
	w.T.Helper()
	var changes []engine.RunningChange
	for _, pair := range pairs {
		key, value, _ := strings.Cut(pair, "=")
		changes = append(changes, engine.RunningChange{Key: key, To: value})
	}
	return w.Set(w.T.Context(), changes, machine, "it is so", by)
}

func (w *Trial) Sets(machine string, pairs ...string) {
	w.T.Helper()
	Must(w.T, w.ChangesTo(Ann, machine, pairs...))
}

func (w *Trial) On(machine string) factory.Config {
	w.T.Helper()
	was := w.Role.Known()
	defer w.Role.Know(was)
	w.Role.Know([]cloud.Host{{ID: 1, Machine: machine, This: true}})
	c, err := w.Config(w.T.Context())
	Must(w.T, err)
	return c
}

func (w *Trial) SetNow() (all []string) {
	w.T.Helper()
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		for _, v := range applied.Running.All() {
			all = append(all, strings.TrimSpace(v.Machine+" "+v.Key+"="+v.Value))
		}
	})
	return all
}
