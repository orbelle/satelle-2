package host

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

const pastTheLease = cloud.LeaseLife + 6*time.Second

func (m *member) mayAct() bool {
	_, may := m.role.may()
	return may
}

func (s *site) lead() string {
	s.t.Helper()
	return strings.Join(column(s.t, s.Owner, "SELECT 'machine ' || host || ' under number ' || term FROM cloud.primes WHERE until > clock_timestamp()"), ", ")
}

func (s *site) stillLeads(was string, m *member) {
	s.t.Helper()
	if now := s.lead(); now != was {
		s.t.Fatalf("the hub had %s as prime, and now %q\n%s", was, now, m.said.String())
	}
}

func (s *site) takingOver() (a, b *member, lead string, goesOn func(breaks bool)) {
	s.t.Helper()
	a, b = s.pair()
	a.serve()
	a.says("this machine is prime under number")
	a.raise("sto_1")
	a.until("the first machine does the work", func() bool { return a.ended("sto_1") })
	a.sentAll()
	a.stop()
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
	b.asked.Store(&asked)
	s.t.Cleanup(func() {
		select {
		case over <- true:
		default:
		}
	})
	b.serve()
	b.until("it fetches the ledger as prime", held.Load)
	lead = s.lead()
	if at := b.at(); !at.led() {
		s.t.Fatalf("it is not named prime:\n%s", b.said.String())
	}
	a.serve()
	a.says("(machine 2) is prime under number")
	neverBothLead(s.t, a, b)
	return a, b, lead, func(breaks bool) { over <- breaks }
}

func (m *member) actsAtNoTimeFor(d time.Duration) {
	m.t.Helper()
	for over := time.After(d); ; {
		if m.mayAct() {
			m.t.Fatal("it acts as prime before it has taken over")
		}
		select {
		case <-over:
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestAMachineThatTakesOverForLongerThanTheLeaseIsPrimeUnderTheSameNumber(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	_, b, lead, goesOn := s.takingOver()
	b.actsAtNoTimeFor(pastTheLease)
	s.stillLeads(lead, b)
	goesOn(false)
	b.until("it has taken over", b.mayAct)
	s.stillLeads(lead, b)
	b.raise("sto_2")
	b.until("it leads the work", func() bool { return b.ended("sto_2") })
	s.stillLeads(lead, b)
}

func TestThePrimeKeepsTheLeadWhileItsCallIsPutTogether(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("(machine 1) is prime under number")
	neverBothLead(t, a, b)
	lead := s.lead()
	a.able.mu.Lock()
	time.Sleep(pastTheLease)
	leads := a.mayAct()
	a.able.mu.Unlock()
	if !leads {
		t.Fatal("it lost the lead while it put its call together")
	}
	a.raise("sto_1")
	a.until("it leads the work", func() bool { return a.ended("sto_1") })
	s.stillLeads(lead, a)
	if strings.Contains(a.said.String(), "the hub does not say which machine is prime") {
		t.Errorf("it says that the hub does not answer:\n%s", a.said.String())
	}
}

func TestAMachineThatCannotTakeOverDoesNotKeepTheLeadByRenewing(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]func(b *member, goesOn func(bool)){
		"the ledger cannot be fetched": func(_ *member, goesOn func(bool)) { goesOn(true) },
		"it hangs for too long": func(b *member, _ func(bool)) {
			b.tenure.mu.Lock()
			defer b.tenure.mu.Unlock()
			b.tenure.until = time.Now()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			a, b, lead, goesOn := s.takingOver()
			term := b.at().Term
			b.actsAtNoTimeFor(pastTheLease)
			s.stillLeads(lead, b)
			fails(b, goesOn)
			a.until("the other machine leads", func() bool {
				if b.mayAct() {
					t.Fatal("the one that cannot take over acts as prime")
				}
				return a.mayAct()
			})
			if now := a.at().Term; now <= term {
				t.Errorf("the other machine leads under number %d after %d", now, term)
			}
		})
	}
}
