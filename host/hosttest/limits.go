package hosttest

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *Trial) OfLimit(operation, agent string) (found []engine.LimitSaid) {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	for _, e := range events {
		if e.Operation != operation {
			continue
		}
		var said engine.LimitSaid
		Must(w.T, json.Unmarshal([]byte(e.Evidence), &said))
		if said.Agent == agent {
			found = append(found, said)
		}
	}
	return found
}

func (w *Trial) HeadNow() (head cloud.Head) {
	head.Sequence, head.Hash = w.Book.Head()
	return head
}

func (w *Trial) DoneByNow(name string) string {
	w.T.Helper()
	who, err := w.Author(w.T.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: name})
	Must(w.T, err)
	return who.Agent
}
