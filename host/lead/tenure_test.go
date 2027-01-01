package lead_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const pastTheLease = cloud.LeaseLife + 6*time.Second

func TestAMachineThatTakesOverForLongerThanTheLeaseIsPrimeUnderTheSameNumber(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	_, b, lead, goesOn := s.TakingOver()
	b.ActsAtNoTimeFor(pastTheLease)
	s.StillLeads(lead, b)
	goesOn(false)
	b.Until("it has taken over", b.MayAct)
	s.StillLeads(lead, b)
	b.RaiseAt("sto_2")
	b.Until("it leads the work", func() bool { return b.Ended("sto_2") })
	s.StillLeads(lead, b)
}

func TestThePrimeKeepsTheLeadWhileItsCallIsPutTogether(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	hosttest.NeverBothLead(t, a, b)
	lead := s.Lead()
	a.Able.Mu.Lock()
	time.Sleep(pastTheLease)
	leads := a.MayAct()
	a.Able.Mu.Unlock()
	if !leads {
		t.Fatal("it lost the lead while it put its call together")
	}
	a.RaiseAt("sto_1")
	a.Until("it leads the work", func() bool { return a.Ended("sto_1") })
	s.StillLeads(lead, a)
	if strings.Contains(a.Said.String(), "the hub does not say which machine is prime") {
		t.Errorf("it says that the hub does not answer:\n%s", a.Said.String())
	}
}

func TestAMachineThatCannotTakeOverDoesNotKeepTheLeadByRenewing(t *testing.T) {
	testutil.Beside(t)
	for name, fails := range map[string]func(s *hosttest.Site, b *hosttest.Member, goesOn func(bool)){
		"the ledger cannot be fetched": func(_ *hosttest.Site, _ *hosttest.Member, goesOn func(bool)) { goesOn(true) },
		"it hangs for too long": func(s *hosttest.Site, b *hosttest.Member, _ func(bool)) {
			b.Tenure.Calls.Lock()
			b.Tenure.Mu.Lock()
			b.Tenure.Until = time.Now()
			b.Tenure.Mu.Unlock()
			b.Tenure.Calls.Unlock()
			s.Passes(time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			a, b, lead, goesOn := s.TakingOver()
			term := b.At().Term
			b.ActsAtNoTimeFor(pastTheLease)
			s.StillLeads(lead, b)
			fails(s, b, goesOn)
			a.Until("the other machine leads", func() bool {
				if b.MayAct() {
					t.Fatal("the one that cannot take over acts as prime")
				}
				return a.MayAct()
			})
			if now := a.At().Term; now <= term {
				t.Errorf("the other machine leads under number %d after %d", now, term)
			}
		})
	}
}

func TestWhatThePrimeSaidLastStandsWhenItKeepsTheLead(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Lacking()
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
			a.Role.Mu.Lock()
			a.Role.Until = time.Now().Add(cloud.LeaseLife / 2)
			a.Role.Mu.Unlock()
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
	a.Asked.Store(&asked)
	a.ServeNow()
	listed := func() bool {
		_, _, lines := b.ListedAs("sto_1")
		return len(lines["orchestrator"]) == 1
	}
	a.Until("the other machine lists what the prime lacks", listed)
	close(late)
	a.Tenure.Calls.Lock()
	a.Tenure.Calls.Unlock()
	if !renewed.Load() {
		t.Fatal("the prime did not renew its lead by itself")
	}
	if !listed() {
		t.Error("a renewal of the lead took back what the prime had said")
	}
}

func TestThePrimeKeepsTheLeadWhileItWritesItsState(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNext(hosttest.Takes)
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("(machine 1) is prime under number")
	a.SentAll()
	lead := s.Lead()
	letGo := a.ComesBack("satelle 2.9.2")
	b.Until("the other machine knows that the prime makes its state", func() bool {
		prime, _ := cloud.PrimeOf(b.Role.Known())
		return prime.ID == 1 && prime.Making()
	})
	time.Sleep(pastTheLease)
	s.StillLeads(lead, a)
	a.RaiseAt("sto_1")
	a.Until("it leads the work", func() bool { return a.Ended("sto_1") })
	if !a.MakesState() {
		t.Fatal("its state is in place already, so this shows nothing")
	}
	letGo()
	a.KeepsItsState()
	s.StillLeads(lead, a)
}
