package host

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (m *member) listed() (this, other cloud.Host, hosts []cloud.Host) {
	m.t.Helper()
	hosts, err := m.askHosts(m.t.Context(), m.server, "trial")
	must(m.t, err)
	for _, h := range hosts {
		if h.This {
			this = h
		} else {
			other = h
		}
	}
	return this, other, hosts
}

func (s *site) leading() (a, b *member) {
	s.t.Helper()
	a, b = s.pair()
	a.entryWait = testutil.Patience
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("(machine 1) is prime under number")
	return a, b
}

func (m *member) moves(name string, within time.Duration) error {
	m.t.Helper()
	_, err := m.Lead(m.t.Context(), name, within, ann)
	return err
}

func (m *member) ledTo() (all []ledger.Event) {
	m.t.Helper()
	return slices.DeleteFunc(m.events0(), func(e ledger.Event) bool { return e.Operation != engine.OpLed })
}

func (m *member) keepsTheRole() {
	m.t.Helper()
	if this, _, _ := m.listed(); !this.Prime || len(m.ledTo()) != 0 {
		m.t.Errorf("the machine is %+v, and its log has %+v", this, m.ledTo())
	}
}

func TestAMoveThatTakesTooLongSaysWhichMachineIsPrime(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		a, b := memorySite(t).leading()
		held := make(chan struct{})
		defer close(held)
		asked := func(r *http.Request) {
			if r.URL.Path == cloud.PrimePath {
				<-held
			}
		}
		a.asked.Store(&asked)
		this, _, hosts := b.listed()
		prime, _ := cloud.PrimeOf(hosts)
		to := cloud.NameOf(hosts, this.ID)
		holds(t, a.moves(to, time.Second), to+" did not become prime in 1s: "+cloud.NameOf(hosts, prime.ID)+" is prime")
	})
}

func TestAMoveThatTheServerRefusesSaysWhyAndLeavesNoEntry(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		a, b := memorySite(t).leading()
		must(t, b.HandBack(t.Context()))
		_, other, _ := a.listed()
		holds(t, a.moves(fmt.Sprintf("machine %d", other.ID), time.Minute), "handed the role back, and satelle join --as lead, run there, ends that")
		a.keepsTheRole()
	})
}

func TestANameThatFitsNoMachineOrSeveralIsRefusedWithThoseThatCanLead(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, _ := s.leading()
		c := s.member(a.clone(), false)
		_, err := c.Join(t.Context(), c.server, "")
		must(t, err)
		must(t, c.HandBack(t.Context()))
		c.serve()
		c.says("(machine 1) is prime under number")
		gone, _, hosts := c.listed()
		var able []string
		for _, h := range hosts {
			if h.ID != gone.ID {
				able = append(able, cloud.NameOf(hosts, h.ID))
			}
		}
		can := "those that can lead are " + strings.Join(able, ", ")
		for name, want := range map[string]string{"cellar": "this factory has no machine cellar: " + can, hostname(): "more than one machine is called " + hostname() + ": name it as machine NUMBER; " + can} {
			if err := a.moves(name, time.Minute); err == nil || err.Error() != want {
				t.Errorf("%s: %v, and not %q", name, err, want)
			}
		}
		a.keepsTheRole()
	})
}

func TestTheEntryOfAMoveReachesTheServerBeforeThePrimeGivesTheRoleUp(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.leading()
		lasts := func() {
			s.memory.LeadEnds(func(_, until time.Time) time.Time { return until.Add(time.Hour) })
		}
		held, err := a.locks(leadLock, answering)
		must(t, err)
		defer held.Close()
		j, err := a.joined()
		must(t, err)
		at, err := client.SignedIn(a.server)
		must(t, err)
		_, other, _ := a.listed()
		lasts()
		_, err = at.Lead(t.Context(), "trial", cloud.Lead{Host: other.ID, Term: j.Term})
		must(t, err)
		a.says("it hands over to a machine that comes first")
		lasts()
		beats := make(chan struct{}, 100)
		asked := func(r *http.Request) {
			if r.URL.Path == cloud.PrimePath {
				beats <- struct{}{}
			}
		}
		b.asked.Store(&asked)
		b.share.hurry.Store(true)
		<-beats
		if this, _, _ := a.listed(); !this.Prime {
			t.Fatal("the machine gave the role up before the entry was written")
		}
		must(t, a.Book.Led(engine.Led{From: "here", To: "there"}, ann))
		must(t, held.Close())
		b.says("this machine is prime under number")
		if led := b.ledTo(); len(led) != 1 || led[0].Actor != ann.Name {
			t.Errorf("the next prime has these entries of the move: %+v", led)
		}
		a.until("both hold the same events", func() bool { return slices.Equal(a.events0(), b.events0()) })
		if aside := b.asidesOf(); len(aside) != 0 {
			t.Errorf("events were set aside: %+v", aside)
		}
	})
}

func TestAServerThatDoesNotKnowTheMoveIsNamedAndNothingChanges(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		a, _ := memorySite(t).leading()
		asked := func(r *http.Request) {
			if r.URL.Path == cloud.LeadPath {
				r.URL.Path += "-unknown"
			}
		}
		a.asked.Store(&asked)
		_, other, _ := a.listed()
		holds(t, a.moves(fmt.Sprintf("machine %d", other.ID), time.Minute), "the server does not know how to move the role to a machine; it needs a newer release")
		a.keepsTheRole()
	})
}

func TestTheLeadGoesToAMachineOnceItsStateIsInPlace(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		a, b := memorySite(t).leading()
		earlier := a.role.known()
		b.stop()
		letGo := b.holdsState("satelle 2.9.2")
		b.reopens()
		b.serve()
		making := func() bool { _, other, _ := a.listed(); return other.Making() }
		a.until("the other machine makes its state", making)
		asks := func() {
			t.Helper()
			holds(t, a.moves("machine 2", 2*time.Second), "that machine makes its state and leads as soon as it is in place")
			a.keepsTheRole()
		}
		asks()
		a.role.know(earlier)
		must(t, a.movesLater(t.Context(), func(s string) { t.Errorf("with an earlier list of the machines serve says %s", s) }))
		if !exists(a.runtime(leadNext)) {
			t.Error("what was asked is forgotten")
		}
		a.stop()
		a.reopens()
		a.serve()
		a.says("the lead is not moved to")
		a.says("the lead has moved since that was asked")
		a.keepsTheRole()
		a.until("the first machine leads again", a.mayAct)
		asks()
		letGo()
		b.says("this machine is prime under number")
		b.until("the log says who moved it", func() bool { return len(b.ledTo()) != 0 })
		if led := b.ledTo(); len(led) != 1 || led[0].Actor != ann.Name || exists(a.runtime(leadNext)) {
			t.Errorf("the entries of the move are %+v", led)
		}
		b.keepsItsState()
	})
}

func TestAnEarlierWishToMoveTheLeadNeverTakesALaterOneAway(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.leading()
		c := s.member(a.clone(), false)
		_, err := c.Join(t.Context(), c.server, "")
		must(t, err)
		c.serve()
		c.says("(machine 1) is prime under number")
		b.stop()
		b.holdsState("satelle 2.9.2")
		b.reopens()
		b.serve()
		a.until("one machine makes its state and one can lead", func() bool {
			hosts, err := a.askHosts(t.Context(), a.server, "trial")
			must(t, err)
			second, _ := hostIn(hosts, 2)
			third, _ := hostIn(hosts, 3)
			return second.Making() && third.Serves && !third.Making()
		})
		a.until("serve knows that the machine makes its state", func() bool { h, _ := hostIn(a.role.known(), 2); return h.Making() })
		j, err := a.joined()
		must(t, err)
		earlier := func(machine int64, term uint64) {
			t.Helper()
			text, err := json.Marshal(nextLead{Machine: machine, Term: term, By: ann})
			must(t, err)
			must(t, replaceFile(a.runtime(leadNext), string(text)))
		}
		laterStays := func(when string) {
			t.Helper()
			var next nextLead
			if path := a.runtime(leadNext); !exists(path) {
				t.Errorf("%s, the later wish is gone", when)
			} else if must(t, json.Unmarshal([]byte(read(t, filepath.Dir(path), leadNext)), &next)); next.Machine != 2 {
				t.Errorf("%s, the wish is for machine %d", when, next.Machine)
			}
		}
		for when, machine := range map[string]int64{"when the server would refuse the earlier one": 99, "when the server would take the earlier one": 3} {
			wished := make(chan error, 1)
			var once sync.Once
			asked := func(r *http.Request) {
				if r.URL.Path == cloud.HostsPath {
					once.Do(func() { wished <- a.leadsLater(2, ann) })
				}
			}
			a.asked.Store(&asked)
			earlier(machine, j.Term)
			must(t, a.movesLater(t.Context(), func(string) {}))
			must(t, <-wished)
			laterStays(when)
			a.keepsTheRole()
		}

		a.stop()
		earlier(3, j.Term+1)
		told, wished := false, false
		must(t, a.movesLater(t.Context(), func(string) {
			told = true
			if held, err := a.locks(leadLock, 0); err == nil {
				must(t, held.Close())
				must(t, a.leadsLater(2, ann))
				wished = true
			}
		}))
		if !told {
			t.Error("the earlier wish is not dropped, so this shows nothing")
		}
		if wished {
			laterStays("when the earlier one is dropped")
		}
	})
}
