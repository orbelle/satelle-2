package lead_test

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheWorkOfAMachineOutOfReachGoesOnAndCounts(t *testing.T) {
	testutil.Beside(t)
	for name, endsAway := range map[string]bool{"it ends while the machine is out of reach": true, "it ends after the machine is heard again": false} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := hosttest.OutageOf(s, "")
			a, b := fl.Hosts[0], fl.Hosts[1]
			fl.Ready()
			fl.Works(a, "sto_1")
			fl.Works(b, "sto_2")
			b.CutOff()
			s.Silent(time.Minute, 2)
			a.KeepsWorkOf(2, time.Minute)
			a.RaiseAt("sto_3")
			a.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "m2: its serve does not run")
			if endsAway {
				b.Opens("sto_2")
				b.Until("it keeps its result", func() bool {
					b.Share.Mu.Lock()
					defer b.Share.Mu.Unlock()
					for _, t := range b.Share.Tasks {
						return t.Result != ""
					}
					return false
				})
			}
			if started, lapsed := a.Did("sto_3", engine.OpStarted), a.Did("sto_2", engine.OpLapsed); len(started)+len(lapsed) != 0 {
				t.Errorf("new work was begun as %+v, and what was under way lapsed as %+v", started, lapsed)
			}
			b.Cut.Store(false)
			a.Until("status names it no more", func() bool { return a.UnheardOf(2).Since.IsZero() })
			b.Opens("sto_2")
			a.Until("its work counts", func() bool { return a.Ended("sto_2") })
			fl.Begins("sto_2", 1)
			if got := a.Finished("sto_2", "first"); len(got) != 1 || got[0].Verdict != engine.Passed || len(a.Did("sto_2", engine.OpLapsed)) != 0 {
				t.Errorf("the step ended as %+v, and lapsed as %+v", got, a.Did("sto_2", engine.OpLapsed))
			}
			for _, m := range fl.Hosts {
				for _, id := range []string{"sto_1", "sto_3"} {
					m.Opens(id)
				}
			}
			a.Until("the others end", func() bool { return a.Ended("sto_1") && a.Ended("sto_3") })
		})
	}
}

func TestWhatAMachineThatLeftWorkedOnStartsAgainAndStillNamesIt(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	s.OnlyWorks(a, 2, "attic")
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	b.CutOff()
	s.Silent(11*time.Minute, 2)
	a.Until("the machine has left the list", func() bool { return !a.ListsMachine(2) })
	a.Opens("sto_1")
	a.Until("its work starts again", func() bool { return a.Runs("sto_2") == "host 1" })
	started, lapsed := a.Did("sto_2", engine.OpStarted), a.Did("sto_2", engine.OpLapsed)
	if len(started) != 2 || started[0].Worker != "host 2" || started[0].Machine != "attic (host 2)" {
		t.Errorf("the work began as %+v", started)
	}
	if len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "attic") {
		t.Errorf("the work lapsed as %+v", lapsed)
	}
	l, err := a.LiveView().Read(t.Context(), 1000)
	hosttest.Must(t, err)
	var who []string
	for _, e := range l.Latest {
		if e.Subject == "sto_2" && e.Operation == engine.OpStarted || e.Operation == engine.OpLapsed {
			who = append(who, e.Who)
		}
	}
	if len(who) != 3 || !strings.HasSuffix(who[1], "@attic") || !strings.HasSuffix(who[2], "@attic") {
		t.Errorf("the log names %q for the second start, the lapse and the first start", who)
	}
	b.Cut.Store(false)
	a.Until("the machine is listed again", func() bool { return a.ListsMachine(2) })
	fl.Works(b, "sto_3")
	a.Opens("sto_2")
	b.Opens("sto_3")
	a.Until("all end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") && a.Ended("sto_3") })
}

func TestWorkIsKeptForTheWholeGraceAlsoWhenItsMachineHasLeftTheList(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = "work_grace = \"30m\"\n"
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	s.OnlyWorks(a, 2, "attic")
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	b.CutOff()
	s.Silent(11*time.Minute, 2)
	a.KeepsWorkOf(2, 11*time.Minute)
	if a.ListsMachine(2) {
		t.Error("the machine is still listed")
	}
	b.Cut.Store(false)
	b.Opens("sto_2")
	a.Until("its work counts", func() bool { return a.Ended("sto_2") })
	fl.Begins("sto_2", 1)
	if lapsed := a.Did("sto_2", engine.OpLapsed); len(lapsed) != 0 {
		t.Errorf("its work lapsed as %+v", lapsed)
	}
	a.Opens("sto_1")
	a.Until("the other ends", func() bool { return a.Ended("sto_1") })
}

func TestAMachineThatSaysItStopsIsNotWaitedFor(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		s := hosttest.MemorySite(t)
		fl := s.Fleet(3, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.PerHost, "look": "true\n"})
		a, b, c := fl.Hosts[0], fl.Hosts[1], fl.Hosts[2]
		fl.Ready()
		fl.Works(a, "sto_1")
		fl.Works(b, "sto_2")
		fl.Works(c, "sto_3")
		a.SentAll()
		s.CutsOffPrime(a)
		b.Stop()
		c.CutOff()
		a.Cut.Store(false)
		a.Until("the prime is heard again", func() bool { return a.At().Away.IsZero() })
		s.Silent(time.Minute, 2, 3)
		a.Until("the work of the one that stopped is given up", func() bool { return len(a.Did("sto_2", engine.OpLapsed)) == 1 })
		a.KeepsWorkOf(3, time.Minute)
		if lapsed := a.Did("sto_3", engine.OpLapsed); len(lapsed) != 0 {
			t.Errorf("the work of the one that is out of reach lapsed as %+v", lapsed)
		}
		if u := a.UnheardOf(2); !u.Since.IsZero() {
			t.Errorf("status says that the one that stopped is waited for: %+v", u)
		}
		c.Cut.Store(false)
		for _, m := range fl.Hosts {
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				m.Opens(id)
			}
		}
		a.Until("all end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") && a.Ended("sto_3") })
		fl.Begins("sto_3", 1)
	})
}

func TestTheWorkOfARemovedMachineStartsAgainAtOnce(t *testing.T) {
	testutil.Beside(t)
	for name, prime := range map[string]bool{"a worker": false, "the prime": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := hosttest.OutageOf(s, "")
			gone, stays, id, its, other := fl.Hosts[1], fl.Hosts[0], int64(2), "sto_2", "sto_1"
			if prime {
				gone, stays, id, its, other = stays, gone, 1, other, its
			}
			fl.Ready()
			fl.Works(fl.Hosts[0], "sto_1")
			fl.Works(fl.Hosts[1], "sto_2")
			fl.Hosts[0].SentAll()
			called := cloud.NameOf(stays.Role.Known(), id)
			gone.CutOff()
			s.Silent(time.Minute, int(id))
			if prime {
				s.NamesAnother(stays)
			}
			stays.KeepsWorkOf(id, time.Minute)
			s.Removes(stays, id)
			stays.Until("the work is given up", func() bool { return len(stays.Did(its, engine.OpLapsed)) == 1 })
			if why := stays.Did(its, engine.OpLapsed)[0].Reason; !strings.Contains(why, called+" is no longer a machine of this factory") {
				t.Errorf("the work was given up because %q", why)
			}
			stays.Opens(other)
			stays.Opens(its)
			stays.Until("the work ends on the other machine", func() bool { return stays.Ended(its) && stays.Ended(other) })
			fl.Begins(its, 2)
			if got := stays.Finished(its, "first"); len(got) != 1 || len(stays.Did(its, engine.OpLapsed)) != 1 {
				t.Errorf("the step ended as %+v, and lapsed as %+v", got, stays.Did(its, engine.OpLapsed))
			}
		})
	}
}
