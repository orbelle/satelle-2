package hosttest

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) RefusedToRun(command string, item ...string) string {
	w.T.Helper()
	w.T.Setenv("CLAUDE_PROJECT_DIR", w.Root)
	call, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": command}})
	Must(w.T, err)
	var out bytes.Buffer
	Must(w.T, factory.MayChange(w.T.Context(), bytes.NewReader(call), &out, item))
	return RefusalIn(w.T, out.String())
}

func (w *Trial) ExceptionNow(id string) engine.Exception {
	w.T.Helper()
	all, err := w.Exceptions()
	Must(w.T, err)
	if x := engine.ExceptionIn(all, id); x != nil {
		return *x
	}
	return engine.Exception{}
}

func (w *Trial) RecordedNow(id string) (x engine.Exception, request engine.Item) {
	w.Book.View(func(_ engine.Applied, state engine.State) {
		if found := engine.ExceptionIn(state.Exceptions, id); found != nil {
			x = *found
			request = *state.Items[x.Request]
		}
	})
	return x, request
}

func (w *Trial) CannotKeep() (mend func()) {
	w.T.Helper()
	at := w.Runtime(factory.ExceptionsFolder)
	Must(w.T, os.RemoveAll(at))
	Write(w.T, at, "in the way")
	return func() { Must(w.T, os.Remove(at)) }
}

func (m *Member) Soon(other *Member, what string, done func() bool) {
	m.T.Helper()
	m.Until(what, func() bool { Hurry(m, other); return done() })
}

func (m *Member) RunsExcepted(command string) bool {
	m.T.Helper()
	open, err := m.ExceptedHere()
	Must(m.T, err)
	if len(open) == 0 {
		return false
	}
	Must(m.T, m.RanUnder(open[0].ID, command))
	return true
}

func (m *Member) RecordedOnce(x engine.Exception) {
	m.T.Helper()
	did := Operations(m.Events0(), x.Request)
	for op, n := range map[string]int{engine.OpCreated: 1, engine.OpExceptionBegun: 1, engine.OpExceptionRan: len(x.Ran)} {
		if got := len(did) - len(slices.DeleteFunc(slices.Clone(did), func(o string) bool { return o == op })); got != n {
			m.T.Errorf("%s stands %d times, and not %d", op, got, n)
		}
	}
}
