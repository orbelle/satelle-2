package host

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const noGrace = "work_grace = \"0s\"\n"

func (s *site) silent(d time.Duration, hosts ...int) {
	s.t.Helper()
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	for _, id := range hosts {
		cloudtest.Exec(s.t, s.Owner, fmt.Sprintf("UPDATE cloud.hosts SET seen = seen - %s, serves = serves - %s WHERE host = %d", by, by, id),
			fmt.Sprintf("UPDATE cloud.leases SET until = until - %s WHERE host = %d", by, id))
	}
}

func (m *member) unheardOf(id int64) (found Unheard) {
	m.t.Helper()
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	if i := slices.IndexFunc(now.Unheard, func(u Unheard) bool { return u.Machine == id }); i >= 0 {
		found = now.Unheard[i]
	}
	return found
}

func (m *member) keepsWorkOf(id int64, away time.Duration) {
	m.t.Helper()
	m.until(fmt.Sprintf("status says that the work of machine %d is kept", id), func() bool {
		u := m.unheardOf(id)
		return !u.Since.IsZero() && m.role.heard().Sub(u.Since) >= away
	})
}

func TestTheWorkOfAMachineOutOfReachGoesOnAndCounts(t *testing.T) {
	t.Parallel()
	for name, endsAway := range map[string]bool{"it ends while the machine is out of reach": true, "it ends after the machine is heard again": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl := outageOf(s, "")
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			fl.works(a, "sto_1")
			fl.works(b, "sto_2")
			b.cutOff()
			s.silent(time.Minute, 2)
			a.keepsWorkOf(2, time.Minute)
			a.raise("sto_3")
			a.lists("sto_3", func(s Status) []Line { return s.Places }, "(machine 2): its serve does not run")
			if endsAway {
				b.opens("sto_2")
				b.until("it keeps its result", func() bool {
					b.share.mu.Lock()
					defer b.share.mu.Unlock()
					for _, t := range b.share.tasks {
						return t.result != ""
					}
					return false
				})
			}
			if started, lapsed := a.did("sto_3", engine.OpStarted), a.did("sto_2", engine.OpLapsed); len(started)+len(lapsed) != 0 {
				t.Errorf("new work was begun as %+v, and what was under way lapsed as %+v", started, lapsed)
			}
			b.cut.Store(false)
			a.until("status names it no more", func() bool { return a.unheardOf(2).Since.IsZero() })
			b.opens("sto_2")
			a.until("its work counts", func() bool { return a.ended("sto_2") })
			fl.begins("sto_2", 1)
			if got := a.finished("sto_2", "first"); len(got) != 1 || got[0].Verdict != engine.Passed || len(a.did("sto_2", engine.OpLapsed)) != 0 {
				t.Errorf("the step ended as %+v, and lapsed as %+v", got, a.did("sto_2", engine.OpLapsed))
			}
			for _, m := range fl.hosts {
				for _, id := range []string{"sto_1", "sto_3"} {
					m.opens(id)
				}
			}
			a.until("the others end", func() bool { return a.ended("sto_1") && a.ended("sto_3") })
		})
	}
}

func TestAMachineThatSaysItStopsIsNotWaitedFor(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(3, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": perHost, "look": "true\n"})
	a, b, c := fl.hosts[0], fl.hosts[1], fl.hosts[2]
	fl.ready()
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	fl.works(c, "sto_3")
	a.sentAll()
	a.cutOff()
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime", "UPDATE cloud.primes SET until = until + interval '1 hour'", "ALTER TABLE cloud.primes ENABLE TRIGGER one_prime")
	b.stop()
	c.cutOff()
	a.cut.Store(false)
	a.until("the prime is heard again", func() bool { return a.at().Away.IsZero() })
	s.silent(time.Minute, 2, 3)
	a.until("the work of the one that stopped is given up", func() bool { return len(a.did("sto_2", engine.OpLapsed)) == 1 })
	a.keepsWorkOf(3, time.Minute)
	if lapsed := a.did("sto_3", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("the work of the one that is out of reach lapsed as %+v", lapsed)
	}
	if u := a.unheardOf(2); !u.Since.IsZero() {
		t.Errorf("status says that the one that stopped is waited for: %+v", u)
	}
	c.cut.Store(false)
	for _, m := range fl.hosts {
		for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
			m.opens(id)
		}
	}
	a.until("all end", func() bool { return a.ended("sto_1") && a.ended("sto_2") && a.ended("sto_3") })
	fl.begins("sto_3", 1)
}

func (s *site) removes(at *member, id int64) {
	s.t.Helper()
	b := s.SignIn(at.server, cloudtest.Ann)
	view := fmt.Sprintf("/f/trial/machines/machine-%d", id)
	if page := b.Submit(b.Open(at.server+view+"?remove=1"), view+"/remove", nil); page.Status != http.StatusSeeOther {
		s.t.Fatalf("machine %d is not removed: %d\n%s", id, page.Status, page.Body)
	}
}

func TestTheWorkOfARemovedMachineStartsAgainAtOnce(t *testing.T) {
	t.Parallel()
	for name, prime := range map[string]bool{"a worker": false, "the prime": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			fl := outageOf(s, "")
			gone, stays, id, its, other := fl.hosts[1], fl.hosts[0], int64(2), "sto_2", "sto_1"
			if prime {
				gone, stays, id, its, other = stays, gone, 1, other, its
			}
			fl.ready()
			fl.works(fl.hosts[0], "sto_1")
			fl.works(fl.hosts[1], "sto_2")
			fl.hosts[0].sentAll()
			called := cloud.NameOf(stays.role.known(), id)
			gone.cutOff()
			s.silent(time.Minute, int(id))
			if prime {
				s.namesAnother(stays)
			}
			stays.keepsWorkOf(id, time.Minute)
			s.removes(stays, id)
			stays.until("the work is given up", func() bool { return len(stays.did(its, engine.OpLapsed)) == 1 })
			if why := stays.did(its, engine.OpLapsed)[0].Reason; !strings.Contains(why, called+" is no longer a machine of this factory") {
				t.Errorf("the work was given up because %q", why)
			}
			stays.opens(other)
			stays.opens(its)
			stays.until("the work ends on the other machine", func() bool { return stays.ended(its) && stays.ended(other) })
			fl.begins(its, 2)
			if got := stays.finished(its, "first"); len(got) != 1 || len(stays.did(its, engine.OpLapsed)) != 1 {
				t.Errorf("the step ended as %+v, and lapsed as %+v", got, stays.did(its, engine.OpLapsed))
			}
		})
	}
}
