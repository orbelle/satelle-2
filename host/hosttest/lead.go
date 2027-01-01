package hosttest

import (
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (m *Member) Listed() (this, other cloud.Host, hosts []cloud.Host) {
	m.T.Helper()
	hosts, err := m.AskHosts(m.T.Context(), m.Server, "trial")
	Must(m.T, err)
	for _, h := range hosts {
		if h.This {
			this = h
		} else {
			other = h
		}
	}
	return this, other, hosts
}

func (s *Site) Leading() (a, b *Member) {
	s.T.Helper()
	a, b = s.Pair()
	a.EntryWait = testutil.Patience
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	return a, b
}

func (m *Member) Moves(name string, within time.Duration) error {
	m.T.Helper()
	_, err := m.Lead(m.T.Context(), name, within, Ann)
	return err
}

func (m *Member) LedTo() (all []ledger.Event) {
	m.T.Helper()
	return slices.DeleteFunc(m.Events0(), func(e ledger.Event) bool { return e.Operation != engine.OpLed })
}

func (m *Member) KeepsTheRole() {
	m.T.Helper()
	if this, _, _ := m.Listed(); !this.Prime || len(m.LedTo()) != 0 {
		m.T.Errorf("the machine is %+v, and its log has %+v", this, m.LedTo())
	}
}
