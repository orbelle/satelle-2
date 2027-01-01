package hosttest

import "github.com/orbelle/satelle/v2/ledger"

func (w *Trial) Events(n int) {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	had := len(events)
	for range n {
		events = ledger.Append(events, ledger.Event{At: "2026-12-22T00:00:00Z", Actor: "ann", ActorKind: ledger.KindPerson, Operation: "noted", Evidence: "{}"})
	}
	Must(w.T, w.Store.Append(events[had:]))
}
