package lead_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const onPrime = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"acts\"\nprime = true\npass = \"last\"\nfail = \"wrong\"\nstuck = \"parked\"\n[steps.last]\nend = true\n[steps.wrong]\nend = true\n" + hosttest.Parks

func TestWhenTheLeadMovesOnlyAStepThatWasRefusedForItIsStartedAgain(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 5
	fl := s.Fleet(2, "", map[string]string{"small.toml": onPrime, "rules.toml": hosttest.OnlyRule}, map[string]string{"acts": `echo start >> $stage/$SATELLE_ITEM
while [ ! -e $stage/open ]; do sleep 0.1; done
case $SATELLE_ITEM in
sto_1 | sto_2 | sto_3)
	if "$SATELLE" ` + hosttest.ActsHere + `; then exit 0; fi
	echo refused > $stage/refused-$SATELLE_ITEM ;;
esac
while [ ! -e $stage/open-$SATELLE_ITEM ]; do sleep 0.1; done
case $SATELLE_ITEM in
sto_1 | sto_5) exit 75 ;;
sto_2 | sto_4) exit 1 ;;
esac
`})
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.Until("the prime has five places", func() bool {
		return slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { o, _ := a.OfferOf(h); return h.This && o.Items == 5 })
	})
	ids := []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5"}
	for _, id := range ids {
		a.RaiseAt(id)
	}
	for _, id := range ids {
		a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
	}
	a.SentAll()
	hosttest.Must(t, a.Moves("machine 2", time.Minute))
	hosttest.Write(t, filepath.Join(fl.Folder, "open"), "")
	for _, id := range ids[:3] {
		a.Until(id+" is refused", func() bool { return factory.Exists(filepath.Join(fl.Folder, "refused-"+id)) })
	}
	for _, id := range ids[2:] {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for id, c := range map[string]struct {
		step    string
		verdict engine.Verdict
	}{"sto_3": {"last", engine.Passed}, "sto_4": {"wrong", engine.Failed}, "sto_5": {"parked", engine.Cannot}} {
		b.Until(id+" goes to "+c.step, func() bool { return b.Stands(id) == c.step })
		fl.Begins(id, 1)
		if got := b.Finished(id, "first"); len(got) != 1 || got[0].Verdict != c.verdict || got[0].From == "" || b.LapsedAs(id, hosttest.LeadMoved) != 0 {
			t.Errorf("%s lapsed as %+v and ended as %+v", id, b.Did(id, engine.OpLapsed), got)
		}
	}
	for _, id := range ids[:2] {
		if b.Runs(id) != "host 1" || b.Starts(id, "first") != 1 {
			t.Errorf("%s is with %q while its script still runs", id, b.Runs(id))
		}
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for _, id := range ids[:2] {
		b.Until(id+" is over", func() bool { return b.Stands(id) != "first" })
		b.StartedAgain(id, "host 1", "host 2")
	}
	a.Until("nothing is noted any more", func() bool { return a.Noted() == 0 })
}

func TestAStepThatWasRefusedWithoutTheLeadIsStartedAgainByWhoeverLeadsNext(t *testing.T) {
	testutil.Beside(t)
	refused := func(t *testing.T) (s *hosttest.Site, fl *hosttest.Fleet) {
		s = hosttest.NewSite(t, cloudtest.Migrated(t))
		fl = s.Fleet(2, "", map[string]string{"small.toml": onPrime, "rules.toml": hosttest.OnlyRule}, map[string]string{"acts": `echo start $PWD >> $stage/$SATELLE_ITEM
while [ ! -e $PWD/../open-$SATELLE_ITEM ]; do sleep 0.1; done
echo $SATELLE_ITEM > made-$SATELLE_ATTEMPT
git add --all
git commit --quiet -m made
"$SATELLE" ` + hosttest.ActsHere + ` || exit 75
`})
		fl.Ready()
		fl.Works(fl.Hosts[0], "sto_1")
		fl.Hosts[0].SentAll()
		return s, fl
	}
	ends := func(m *hosttest.Member, on ...string) {
		m.T.Helper()
		m.Until("the step is over", func() bool { return m.Stands("sto_1") != "first" })
		m.StartedAgain("sto_1", on...)
		it, err := m.Item("sto_1")
		hosttest.Must(m.T, err)
		if got := hosttest.Git(m.T, m.Child, "log", "--format=", "--name-only", it.Revision.ID); !strings.Contains(got, "made-2") || strings.Contains(got, "made-1") {
			m.T.Errorf("the revision holds what these commits made: %q", got)
		}
	}
	t.Run("lost by silence, and another leads", func(t *testing.T) {
		testutil.Beside(t)
		s, fl := refused(t)
		a, b := fl.Hosts[0], fl.Hosts[1]
		a.CutOff()
		s.Passes(time.Minute, a)
		b.Says("this machine is prime under number")
		b.KeepsWorkOf(1, time.Minute)
		event := a.Did("sto_1", engine.OpStarted)
		a.Opens("sto_1")
		a.Until("the attempt has ended there", func() bool { return a.LapsedAs("sto_1", hosttest.LeadMoved) == 1 })
		note := a.Runtime(factory.CutFolder, fmt.Sprint(a.Cuts()[0].Event)+".json")
		if len(event) != 1 || a.Noted() != 1 || !factory.Exists(note) {
			t.Errorf("%d notes are kept, and %s is there: %v", a.Noted(), note, factory.Exists(note))
		}
		if b.Runs("sto_1") != "host 1" || b.Starts("sto_1", "first") != 1 || len(b.Did("sto_1", engine.OpLapsed)) != 0 {
			t.Errorf("the next prime did not wait: the step is with %q", b.Runs("sto_1"))
		}
		b.Opens("sto_1")
		a.Cut.Store(false)
		ends(b, "host 1", "host 2")
		a.Until("both hold one ledger, and nothing is noted any more", func() bool { return a.Noted() == 0 && slices.Equal(a.Events0(), b.Events0()) })
		files, err := a.AsideFiles()
		hosttest.Must(t, err)
		if len(files) != 1 {
			t.Fatalf("what was set aside is in %v", files)
		}
		data, err := os.ReadFile(files[0])
		hosttest.Must(t, err)
		if !strings.Contains(string(data), engine.OpLapsed) {
			t.Errorf("the end of the attempt is not in what was set aside: %s", data)
		}
		b.Until("the ledger names what was set aside", func() bool {
			said := b.AsidesOf()
			return len(said) == 1 && said[0].File == files[0]
		})
	})
	t.Run("lost by silence, and the same machine leads again", func(t *testing.T) {
		testutil.Beside(t)
		s, fl := refused(t)
		a, b := fl.Hosts[0], fl.Hosts[1]
		b.CutOff()
		a.CutOff()
		s.Passes(time.Minute, a, b)
		a.Opens("sto_1")
		a.Until("the attempt has ended", func() bool { return a.LapsedAs("sto_1", hosttest.LeadMoved) == 1 })
		a.Cut.Store(false)
		ends(a, "host 1", "host 1")
		if why := a.PassedOver(engine.Action{Item: "sto_1", Step: "first"}, "host 1"); why != "" || a.AsideCount() != 0 {
			t.Errorf("the machine is passed over: %q, and %d files are set aside", why, a.AsideCount())
		}
	})
	t.Run("another led and went away before it ended the attempt, and serve starts again", func(t *testing.T) {
		testutil.Beside(t)
		s, fl := refused(t)
		a, b := fl.HandsBack()
		a.Until("both hold one ledger", func() bool { return slices.Equal(a.Events0(), b.Events0()) })
		b.CutOff()
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = until + interval '1 hour'")
		a.Opens("sto_1")
		a.Until("the end of the attempt is set aside", func() bool { return a.AsideCount() == 1 && a.Runs("sto_1") == "host 1" })
		if lapsed := a.Did("sto_1", engine.OpLapsed); len(lapsed) != 0 || a.Noted() != 1 {
			t.Errorf("it lapsed as %+v, and %d notes are kept", lapsed, a.Noted())
		}
		a.Stop()
		hosttest.Must(t, a.Close())
		f, err := host.Open(a.Root)
		hosttest.Must(t, err)
		a.Factory = f
		s.Silent(2*time.Minute, 2)
		cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
		a.ServeNow()
		ends(a, "host 1", "host 1")
	})
}
