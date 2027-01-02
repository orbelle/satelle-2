package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const pastTheLease = cloud.LeaseLife + 6*time.Second

func (m *member) mayAct() bool {
	_, may := m.role.may()
	return may
}

func (s *site) lead() string {
	s.t.Helper()
	if s.memory != nil {
		host, number, until := s.memory.Prime()
		if host == 0 || !until.After(time.Now()) {
			return ""
		}
		return fmt.Sprintf("machine %d under number %d", host, number)
	}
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
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		_, b, lead, goesOn := s.takingOver()
		b.actsAtNoTimeFor(pastTheLease)
		s.stillLeads(lead, b)
		goesOn(false)
		b.until("it has taken over", b.mayAct)
		s.stillLeads(lead, b)
		b.raise("sto_2")
		b.until("it leads the work", func() bool { return b.ended("sto_2") })
		s.stillLeads(lead, b)
	})
}

func TestThePrimeKeepsTheLeadWhileItsCallIsPutTogether(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		neverBothLead(t, a, b)
		lead := s.lead()
		a.crowd.mu.Lock()
		time.Sleep(pastTheLease)
		leads := a.mayAct()
		a.crowd.mu.Unlock()
		if !leads {
			t.Fatal("it lost the lead while it put its call together")
		}
		a.raise("sto_1")
		a.until("it leads the work", func() bool { return a.ended("sto_1") })
		s.stillLeads(lead, a)
		if strings.Contains(a.said.String(), "the hub does not say which machine is prime") {
			t.Errorf("it says that the hub does not answer:\n%s", a.said.String())
		}
	})
}

func TestAMachineThatCannotTakeOverDoesNotKeepTheLeadByRenewing(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]func(s *site, b *member, goesOn func(bool)){
		"the ledger cannot be fetched": func(_ *site, _ *member, goesOn func(bool)) { goesOn(true) },
		"it hangs for too long": func(s *site, b *member, _ func(bool)) {
			b.tenure.calls.Lock()
			b.tenure.mu.Lock()
			b.tenure.until = time.Now()
			b.tenure.mu.Unlock()
			b.tenure.calls.Unlock()
			s.passes(time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				a, b, lead, goesOn := s.takingOver()
				term := b.at().Term
				b.actsAtNoTimeFor(pastTheLease)
				s.stillLeads(lead, b)
				fails(s, b, goesOn)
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
		})
	}
}

func TestWhatThePrimeSaidLastStandsWhenItKeepsTheLead(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.lacking()
		var said, renewed atomic.Bool
		renewing, late := make(chan struct{}), make(chan struct{})
		asked := func(r *http.Request) {
			if r.URL.Path != cloud.PrimePath {
				return
			}
			data, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(data))
			var beat cloud.Beat
			if json.Unmarshal(data, &beat) != nil {
				return
			}
			var goesOn chan struct{}
			switch {
			case beat.Term != 0 && said.CompareAndSwap(false, true):
				a.role.mu.Lock()
				a.role.until = time.Now().Add(cloud.LeaseLife / 2)
				a.role.mu.Unlock()
				goesOn = renewing
			case beat.Term == 0 && said.Load() && renewed.CompareAndSwap(false, true):
				close(renewing)
				goesOn = late
			case beat.Term == 0:
				return
			}
			select {
			case <-goesOn:
			case <-r.Context().Done():
			}
		}
		a.asked.Store(&asked)
		a.serve()
		listed := func() bool {
			_, _, lines := b.listedAs("sto_1")
			return len(lines["orchestrator"]) == 1
		}
		a.until("the other machine lists what the prime lacks", listed)
		close(late)
		a.tenure.calls.Lock()
		a.tenure.calls.Unlock()
		if !renewed.Load() {
			t.Fatal("the prime did not renew its lead by itself")
		}
		if !listed() {
			t.Error("a renewal of the lead took back what the prime had said")
		}
	})
}

func TestThePrimeKeepsTheLeadWhileItWritesItsState(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serveNext(takes)
		a.says("this machine is prime under number")
		b.serve()
		b.says("(machine 1) is prime under number")
		a.sentAll()
		lead := s.lead()
		letGo := a.comesBack("satelle 2.9.2")
		b.until("the other machine knows that the prime makes its state", func() bool {
			prime, _ := cloud.PrimeOf(b.role.known())
			return prime.ID == 1 && prime.Making()
		})
		time.Sleep(pastTheLease)
		s.stillLeads(lead, a)
		a.raise("sto_1")
		a.until("it leads the work", func() bool { return a.ended("sto_1") })
		if !a.makesState() {
			t.Fatal("its state is in place already, so this shows nothing")
		}
		letGo()
		a.keepsItsState()
		s.stillLeads(lead, a)
	})
}
