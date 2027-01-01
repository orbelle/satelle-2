package hosttest

import (
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func (m *Member) MayAct() bool {
	_, may := m.Role.May()
	return may
}

func (s *Site) Lead() string {
	s.T.Helper()
	return strings.Join(Column(s.T, s.Owner, "SELECT 'machine ' || host || ' under number ' || term FROM cloud.primes WHERE until > clock_timestamp()"), ", ")
}

func (s *Site) StillLeads(was string, m *Member) {
	s.T.Helper()
	if now := s.Lead(); now != was {
		s.T.Fatalf("the hub had %s as prime, and now %q\n%s", was, now, m.Said.String())
	}
}

func (s *Site) TakingOver() (a, b *Member, lead string, goesOn func(breaks bool)) {
	s.T.Helper()
	a, b = s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	a.RaiseAt("sto_1")
	a.Until("the first machine does the work", func() bool { return a.Ended("sto_1") })
	a.SentAll()
	a.Stop()
	var held, broken atomic.Bool
	over := make(chan bool, 1)
	asked := func(r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != cloud.EventsPath {
			return
		}
		if held.CompareAndSwap(false, true) && <-over {
			broken.Store(true)
		}
		if broken.Load() {
			panic(http.ErrAbortHandler)
		}
	}
	b.Asked.Store(&asked)
	s.T.Cleanup(func() {
		select {
		case over <- true:
		default:
		}
	})
	b.ServeNow()
	b.Until("it fetches the ledger as prime", held.Load)
	lead = s.Lead()
	if at := b.At(); !at.Led() {
		s.T.Fatalf("it is not named prime:\n%s", b.Said.String())
	}
	a.ServeNow()
	a.Says("(machine 2) is prime under number")
	NeverBothLead(s.T, a, b)
	return a, b, lead, func(breaks bool) { over <- breaks }
}

func (m *Member) ActsAtNoTimeFor(d time.Duration) {
	m.T.Helper()
	for over := time.After(d); ; {
		if m.MayAct() {
			m.T.Fatal("it acts as prime before it has taken over")
		}
		select {
		case <-over:
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}
