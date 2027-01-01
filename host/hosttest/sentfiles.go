package hosttest

import "github.com/orbelle/satelle/v2/engine"

func (m *Member) LastOn(id, step string) (who string) {
	m.T.Helper()
	for _, begun := range m.Did(id, engine.OpStarted) {
		if begun.Step == step {
			who = begun.Worker
		}
	}
	return who
}
