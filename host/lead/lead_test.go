package lead_test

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
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAMoveThatTakesTooLongSaysWhichMachineIsPrime(t *testing.T) {
	testutil.Beside(t)
	a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).Leading()
	held := make(chan struct{})
	defer close(held)
	asked := func(r *http.Request) {
		if r.URL.Path == cloud.PrimePath {
			<-held
		}
	}
	a.Asked.Store(&asked)
	this, _, hosts := b.Listed()
	prime, _ := cloud.PrimeOf(hosts)
	to := cloud.NameOf(hosts, this.ID)
	hosttest.Holds(t, a.Moves(to, time.Second), to+" did not become prime in 1s: "+cloud.NameOf(hosts, prime.ID)+" is prime")
}

func TestAMoveThatTheServerRefusesSaysWhyAndLeavesNoEntry(t *testing.T) {
	testutil.Beside(t)
	a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).Leading()
	hosttest.Must(t, b.HandBack(t.Context()))
	_, other, _ := a.Listed()
	hosttest.Holds(t, a.Moves(fmt.Sprintf("machine %d", other.ID), time.Minute), "handed the role back, and satelle join --as lead, run there, ends that")
	a.KeepsTheRole()
}

func TestANameThatFitsNoMachineOrSeveralIsRefusedWithThoseThatCanLead(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, _ := s.Leading()
	c := s.Member(a.Clone(), false)
	_, err := c.Join(t.Context(), c.Server, "")
	hosttest.Must(t, err)
	hosttest.Must(t, c.HandBack(t.Context()))
	c.ServeNow()
	c.Says("(machine 1) is prime under number")
	gone, _, hosts := c.Listed()
	var able []string
	for _, h := range hosts {
		if h.ID != gone.ID {
			able = append(able, cloud.NameOf(hosts, h.ID))
		}
	}
	can := "those that can lead are " + strings.Join(able, ", ")
	for name, want := range map[string]string{"cellar": "this factory has no machine cellar: " + can, factory.Hostname(): "more than one machine is called " + factory.Hostname() + ": name it as machine NUMBER; " + can} {
		if err := a.Moves(name, time.Minute); err == nil || err.Error() != want {
			t.Errorf("%s: %v, and not %q", name, err, want)
		}
	}
	a.KeepsTheRole()
}

func TestTheEntryOfAMoveReachesTheServerBeforeThePrimeGivesTheRoleUp(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Leading()
	lasts := func() {
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = until + interval '1 hour'")
	}
	held, err := a.Locks(lead.LeadLock, factory.Answering)
	hosttest.Must(t, err)
	defer held.Close()
	j, err := a.Membership()
	hosttest.Must(t, err)
	at, err := client.SignedIn(a.Server)
	hosttest.Must(t, err)
	_, other, _ := a.Listed()
	lasts()
	_, err = at.Lead(t.Context(), "trial", cloud.Lead{Host: other.ID, Term: j.Term})
	hosttest.Must(t, err)
	a.Says("it hands over to a machine that comes first")
	lasts()
	beats := make(chan struct{}, 100)
	asked := func(r *http.Request) {
		if r.URL.Path == cloud.PrimePath {
			beats <- struct{}{}
		}
	}
	b.Asked.Store(&asked)
	b.Share.Hurry.Store(true)
	<-beats
	if this, _, _ := a.Listed(); !this.Prime {
		t.Fatal("the machine gave the role up before the entry was written")
	}
	hosttest.Must(t, a.Book.Led(engine.Led{From: "here", To: "there"}, hosttest.Ann))
	hosttest.Must(t, held.Close())
	b.Says("this machine is prime under number")
	if led := b.LedTo(); len(led) != 1 || led[0].Actor != hosttest.Ann.Name {
		t.Errorf("the next prime has these entries of the move: %+v", led)
	}
	a.Until("both hold the same events", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
	if aside := b.AsidesOf(); len(aside) != 0 {
		t.Errorf("events were set aside: %+v", aside)
	}
}

func TestAServerThatDoesNotKnowTheMoveIsNamedAndNothingChanges(t *testing.T) {
	testutil.Beside(t)
	a, _ := hosttest.NewSite(t, cloudtest.Migrated(t)).Leading()
	asked := func(r *http.Request) {
		if r.URL.Path == cloud.LeadPath {
			r.URL.Path += "-unknown"
		}
	}
	a.Asked.Store(&asked)
	_, other, _ := a.Listed()
	hosttest.Holds(t, a.Moves(fmt.Sprintf("machine %d", other.ID), time.Minute), "the server does not know how to move the role to a machine; it needs a newer release")
	a.KeepsTheRole()
}

func TestTheLeadGoesToAMachineOnceItsStateIsInPlace(t *testing.T) {
	testutil.Beside(t)
	a, b := hosttest.NewSite(t, cloudtest.Migrated(t)).Leading()
	earlier := a.Role.Known()
	b.Stop()
	letGo := b.HoldsState("satelle 2.9.2")
	b.Reopens()
	b.ServeNow()
	making := func() bool { _, other, _ := a.Listed(); return other.Making() }
	a.Until("the other machine makes its state", making)
	asks := func() {
		t.Helper()
		hosttest.Holds(t, a.Moves("machine 2", 2*time.Second), "that machine makes its state and leads as soon as it is in place")
		a.KeepsTheRole()
	}
	asks()
	a.Role.Know(earlier)
	hosttest.Must(t, a.MovesLater(t.Context(), func(s string) { t.Errorf("with an earlier list of the machines serve says %s", s) }))
	if !factory.Exists(a.Runtime(lead.LeadNext)) {
		t.Error("what was asked is forgotten")
	}
	a.Stop()
	a.Reopens()
	a.ServeNow()
	a.Says("the lead is not moved to")
	a.Says("the lead has moved since that was asked")
	a.KeepsTheRole()
	a.Until("the first machine leads again", a.MayAct)
	asks()
	letGo()
	b.Says("this machine is prime under number")
	b.Until("the log says who moved it", func() bool { return len(b.LedTo()) != 0 })
	if led := b.LedTo(); len(led) != 1 || led[0].Actor != hosttest.Ann.Name || factory.Exists(a.Runtime(lead.LeadNext)) {
		t.Errorf("the entries of the move are %+v", led)
	}
	b.KeepsItsState()
}

func TestAnEarlierWishToMoveTheLeadNeverTakesALaterOneAway(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Leading()
	c := s.Member(a.Clone(), false)
	_, err := c.Join(t.Context(), c.Server, "")
	hosttest.Must(t, err)
	c.ServeNow()
	c.Says("(machine 1) is prime under number")
	b.Stop()
	b.HoldsState("satelle 2.9.2")
	b.Reopens()
	b.ServeNow()
	a.Until("one machine makes its state and one can lead", func() bool {
		hosts, err := a.AskHosts(t.Context(), a.Server, "trial")
		hosttest.Must(t, err)
		second, _ := lead.HostIn(hosts, 2)
		third, _ := lead.HostIn(hosts, 3)
		return second.Making() && third.Serves && !third.Making()
	})
	a.Until("serve knows that the machine makes its state", func() bool { h, _ := lead.HostIn(a.Role.Known(), 2); return h.Making() })
	j, err := a.Membership()
	hosttest.Must(t, err)
	earlier := func(machine int64, term uint64) {
		t.Helper()
		text, err := json.Marshal(lead.NextLead{Machine: machine, Term: term, By: hosttest.Ann})
		hosttest.Must(t, err)
		hosttest.Must(t, factory.ReplaceFile(a.Runtime(lead.LeadNext), string(text)))
	}
	laterStays := func(when string) {
		t.Helper()
		var next lead.NextLead
		if path := a.Runtime(lead.LeadNext); !factory.Exists(path) {
			t.Errorf("%s, the later wish is gone", when)
		} else if hosttest.Must(t, json.Unmarshal([]byte(hosttest.Read(t, filepath.Dir(path), lead.LeadNext)), &next)); next.Machine != 2 {
			t.Errorf("%s, the wish is for machine %d", when, next.Machine)
		}
	}
	for when, machine := range map[string]int64{"when the server would refuse the earlier one": 99, "when the server would take the earlier one": 3} {
		wished := make(chan error, 1)
		var once sync.Once
		asked := func(r *http.Request) {
			if r.URL.Path == cloud.HostsPath {
				once.Do(func() { wished <- a.LeadsLater(2, hosttest.Ann) })
			}
		}
		a.Asked.Store(&asked)
		earlier(machine, j.Term)
		hosttest.Must(t, a.MovesLater(t.Context(), func(string) {}))
		hosttest.Must(t, <-wished)
		laterStays(when)
		a.KeepsTheRole()
	}

	a.Stop()
	earlier(3, j.Term+1)
	told, wished := false, false
	hosttest.Must(t, a.MovesLater(t.Context(), func(string) {
		told = true
		if held, err := a.Locks(lead.LeadLock, 0); err == nil {
			hosttest.Must(t, held.Close())
			hosttest.Must(t, a.LeadsLater(2, hosttest.Ann))
			wished = true
		}
	}))
	if !told {
		t.Error("the earlier wish is not dropped, so this shows nothing")
	}
	if wished {
		laterStays("when the earlier one is dropped")
	}
}
