package hosttest

import "github.com/orbelle/satelle/v2/ledger"

func (w *Trial) Last() ledger.Event {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	return events[len(events)-1]
}
