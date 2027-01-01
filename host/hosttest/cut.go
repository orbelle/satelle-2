package hosttest

import (
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const LeadMoved = "the lead moved away from "

func (m *Member) Stands(id string) string {
	m.T.Helper()
	it, err := m.Item(id)
	Must(m.T, err)
	return it.Step
}

func (m *Member) StartedAgain(id string, on ...string) {
	m.T.Helper()
	var who []string
	for _, a := range m.Did(id, engine.OpStarted) {
		who = append(who, a.Worker)
	}
	if !slices.Equal(who, on) {
		m.T.Errorf("the step of %s was started on %v and not on %v", id, who, on)
	}
	if lapsed := m.Did(id, engine.OpLapsed); len(lapsed) != len(on)-1 || m.LapsedAs(id, LeadMoved) != len(lapsed) {
		m.T.Errorf("the attempts of %s lapsed as %+v", id, lapsed)
	}
	if got := m.Finished(id, "first"); len(got) != 1 || got[0].Verdict != engine.Passed || m.Stands(id) != "last" {
		m.T.Errorf("%s is at %s, and the results of its step are %+v", id, m.Stands(id), got)
	}
	for _, to := range m.Did(id, engine.OpMoved) {
		if to.To != "last" {
			m.T.Errorf("%s went to %s", id, to.To)
		}
	}
}

func (m *Member) Noted() int {
	m.T.Helper()
	files, err := filepath.Glob(m.Runtime(factory.CutFolder, "*"))
	Must(m.T, err)
	return len(files)
}
