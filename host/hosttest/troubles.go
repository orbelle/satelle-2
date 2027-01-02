package hosttest

import (
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *Trial) OpenTroubles() (open []engine.Trouble) {
	w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Troubles })
	return open
}

func (w *Trial) Quill() (found engine.Trouble) {
	for _, t := range w.OpenTroubles() {
		if strings.HasPrefix(t.Title, "tool quill") {
			return t
		}
	}
	return found
}

func (w *Trial) WithoutONE() (found engine.Trouble) {
	for _, t := range w.OpenTroubles() {
		if strings.HasPrefix(t.Title, "secret ONE") {
			return t
		}
	}
	return found
}

func (m *Member) OfTrouble(operation string) (found []ledger.Event) {
	m.T.Helper()
	for _, e := range m.Events0() {
		if e.Operation == operation && strings.Contains(e.Evidence, "tool quill") {
			found = append(found, e)
		}
	}
	return found
}

func (m *Member) Name() string {
	for _, h := range m.Role.Known() {
		if h.This {
			return h.Name()
		}
	}
	return ""
}
