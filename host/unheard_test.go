package host

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const noGrace = "work_grace = \"0s\"\n"

func (s *site) silent(d time.Duration, hosts ...int) {
	s.t.Helper()
	if s.memory != nil {
		s.memory.Silent(d, hosts...)
		return
	}
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	change := "BEGIN; SELECT pg_advisory_xact_lock(id) FROM cloud.factories; "
	for _, id := range hosts {
		change += fmt.Sprintf("UPDATE cloud.hosts SET seen = seen - %s, serves = serves - %s WHERE host = %d; ", by, by, id)
		change += fmt.Sprintf("UPDATE cloud.leases SET until = until - %s WHERE host = %d; ", by, id)
	}
	cloudtest.Exec(s.t, s.Owner, change+"COMMIT")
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
			a.lists("sto_3", func(s Status) []Line { return s.Places }, "m2: its serve does not run")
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

func (s *site) onlyWorks(prime *member, id int64, name string) {
	s.t.Helper()
	cloudtest.Exec(s.t, s.Owner, fmt.Sprintf("UPDATE cloud.credentials SET factory = 'trial', signed = '%s', machine = '%s' WHERE id = %d", cloud.ByDevice, name, id))
	prime.until("the prime knows "+name, func() bool { return cloud.NameOf(prime.role.known(), id) == name })
}

func (m *member) listsMachine(id int64) bool {
	m.t.Helper()
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	return slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.ID == id })
}

func TestWhatAMachineThatLeftWorkedOnStartsAgainAndStillNamesIt(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	s.onlyWorks(a, 2, "attic")
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	b.cutOff()
	s.silent(11*time.Minute, 2)
	a.until("the machine has left the list", func() bool { return !a.listsMachine(2) })
	a.opens("sto_1")
	a.until("its work starts again", func() bool { return a.runs("sto_2") == "host 1" })
	started, lapsed := a.did("sto_2", engine.OpStarted), a.did("sto_2", engine.OpLapsed)
	if len(started) != 2 || started[0].Worker != "host 2" || started[0].Machine != "attic (host 2)" {
		t.Errorf("the work began as %+v", started)
	}
	if len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "attic") {
		t.Errorf("the work lapsed as %+v", lapsed)
	}
	l, err := a.liveView().Read(t.Context(), 1000)
	must(t, err)
	var who []string
	for _, e := range l.Latest {
		if e.Subject == "sto_2" && e.Operation == engine.OpStarted || e.Operation == engine.OpLapsed {
			who = append(who, e.Who)
		}
	}
	if len(who) != 3 || !strings.HasSuffix(who[1], "@attic") || !strings.HasSuffix(who[2], "@attic") {
		t.Errorf("the log names %q for the second start, the lapse and the first start", who)
	}
	b.cut.Store(false)
	a.until("the machine is listed again", func() bool { return a.listsMachine(2) })
	fl.works(b, "sto_3")
	a.opens("sto_2")
	b.opens("sto_3")
	a.until("all end", func() bool { return a.ended("sto_1") && a.ended("sto_2") && a.ended("sto_3") })
}

func TestWorkIsKeptForTheWholeGraceAlsoWhenItsMachineHasLeftTheList(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.grace = "work_grace = \"30m\"\n"
	fl := outageOf(s, "")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	s.onlyWorks(a, 2, "attic")
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	b.cutOff()
	s.silent(11*time.Minute, 2)
	a.keepsWorkOf(2, 11*time.Minute)
	if a.listsMachine(2) {
		t.Error("the machine is still listed")
	}
	b.cut.Store(false)
	b.opens("sto_2")
	a.until("its work counts", func() bool { return a.ended("sto_2") })
	fl.begins("sto_2", 1)
	if lapsed := a.did("sto_2", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("its work lapsed as %+v", lapsed)
	}
	a.opens("sto_1")
	a.until("the other ends", func() bool { return a.ended("sto_1") })
}

func TestAMachineThatSaysItStopsIsNotWaitedFor(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(3, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": perHost, "look": "true\n"})
		a, b, c := fl.hosts[0], fl.hosts[1], fl.hosts[2]
		fl.ready()
		on := fl.eachWorks()
		stopped, kept := on[1], on[2]
		a.sentAll()
		s.cutsOffPrime(a)
		b.stop()
		c.cutOff()
		a.cut.Store(false)
		a.until("the prime is heard again", func() bool { return a.at().Away.IsZero() })
		s.silent(time.Minute, 2, 3)
		a.until("the work of the one that stopped is given up", func() bool { return len(a.did(stopped, engine.OpLapsed)) == 1 })
		a.keepsWorkOf(3, time.Minute)
		if lapsed := a.did(kept, engine.OpLapsed); len(lapsed) != 0 {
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
		fl.begins(kept, 1)
	})
}

func TestASlowMachineThatStopsIsStillHeardToStop(t *testing.T) {
	t.Parallel()
	const unheard = "the hub is not told that this machine leaves"
	stops := func(by *member, id int64) {
		by.t.Helper()
		by.until("the other machine hears that it stops", func() bool {
			return slices.ContainsFunc(by.role.known(), func(h cloud.Host) bool { said, _ := offered(h); return h.ID == id && said.Stops && !h.Serves })
		})
	}
	t.Run("the prime, when each call takes long", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			fl := outageOf(memorySite(t), "")
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			var calls atomic.Int32
			a.whenAsking(func(*http.Request) { calls.Add(1); time.Sleep(answering * 6 / 10) })
			a.raise("sto_1")
			if j, err := a.Joined(); err != nil || j.Unsent == 0 {
				t.Fatalf("it has nothing left to send when it stops: %+v %v", j, err)
			}
			before := calls.Load()
			a.stop()
			if n := calls.Load() - before; n < 2 {
				t.Errorf("it made %d calls while it stopped, which do not take longer than one may", n)
			}
			if said := a.said.String(); strings.Contains(said, unheard) {
				t.Errorf("it says\n%s", said)
			}
			stops(b, 1)
		})
	})
	t.Run("a worker, when it takes long to put together what it says", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			fl := outageOf(memorySite(t), "")
			a, b := fl.hosts[0], fl.hosts[1]
			fl.ready()
			b.cutOff()
			b.stop()
			b.cut.Store(false)
			write(t, b.runtime("refused", "torn.json"), "{")
			slow := false
			b.tell = func(string) { slow = true; time.Sleep(answering * 11 / 10) }
			b.leave(func(said string) { t.Errorf("it says %s", said) })
			if !slow {
				t.Error("it did not take long")
			}
			stops(a, 2)
		})
	})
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
