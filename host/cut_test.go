package host

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	leadMoved = "the lead moved away from "
	onPrime   = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"acts\"\nprime = true\npass = \"last\"\nfail = \"wrong\"\nstuck = \"parked\"\n[steps.last]\nend = true\n[steps.wrong]\nend = true\n" + parks
)

func (m *member) stands(id string) string {
	m.t.Helper()
	it, err := m.item(id)
	must(m.t, err)
	return it.Step
}

func (m *member) startedAgain(id string, on ...string) {
	m.t.Helper()
	var who []string
	for _, a := range m.did(id, engine.OpStarted) {
		who = append(who, a.Worker)
	}
	if !slices.Equal(who, on) {
		m.t.Errorf("the step of %s was started on %v and not on %v", id, who, on)
	}
	if lapsed := m.did(id, engine.OpLapsed); len(lapsed) != len(on)-1 || m.lapsedAs(id, leadMoved) != len(lapsed) {
		m.t.Errorf("the attempts of %s lapsed as %+v", id, lapsed)
	}
	if got := m.finished(id, "first"); len(got) != 1 || got[0].Verdict != engine.Passed || m.stands(id) != "last" {
		m.t.Errorf("%s is at %s, and the results of its step are %+v", id, m.stands(id), got)
	}
	for _, to := range m.did(id, engine.OpMoved) {
		if to.To != "last" {
			m.t.Errorf("%s went to %s", id, to.To)
		}
	}
}

func (m *member) noted() int {
	m.t.Helper()
	files, err := filepath.Glob(m.runtime(cutFolder, "*"))
	must(m.t, err)
	return len(files)
}

func TestWhenTheLeadMovesOnlyAStepThatWasRefusedForItIsStartedAgain(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.items = 5
		fl := s.fleet(2, "", map[string]string{"small.toml": onPrime, "rules.toml": onlyRule}, map[string]string{"acts": `echo start >> $stage/$SATELLE_ITEM
` + awaits("$stage/open") + `case $SATELLE_ITEM in
sto_1 | sto_2 | sto_3)
	if "$SATELLE" ` + actsHere + `; then exit 0; fi
	echo refused > $stage/refused-$SATELLE_ITEM ;;
esac
` + awaits("$stage/open-$SATELLE_ITEM") + `case $SATELLE_ITEM in
sto_1 | sto_5) exit 75 ;;
sto_2 | sto_4) exit 1 ;;
esac
`})
		fl.ready()
		a, b := fl.hosts[0], fl.hosts[1]
		a.until("the prime has five places", func() bool {
			return slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { o, _ := a.offerOf(h); return h.This && o.Items == 5 })
		})
		ids := []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5"}
		for _, id := range ids {
			a.raise(id)
		}
		for _, id := range ids {
			a.until(id+" is begun", func() bool { return exists(filepath.Join(fl.stage, id)) })
		}
		a.sentAll()
		must(t, a.moves("machine 2", time.Minute))
		write(t, filepath.Join(fl.stage, "open"), "")
		for _, id := range ids[:3] {
			a.until(id+" is refused", func() bool { return exists(filepath.Join(fl.stage, "refused-"+id)) })
		}
		for _, id := range ids[2:] {
			write(t, filepath.Join(fl.stage, "open-"+id), "")
		}
		for id, c := range map[string]struct {
			step    string
			verdict engine.Verdict
		}{"sto_3": {"last", engine.Passed}, "sto_4": {"wrong", engine.Failed}, "sto_5": {"parked", engine.Cannot}} {
			b.until(id+" goes to "+c.step, func() bool { return b.stands(id) == c.step })
			fl.begins(id, 1)
			if got := b.finished(id, "first"); len(got) != 1 || got[0].Verdict != c.verdict || got[0].From == "" || b.lapsedAs(id, leadMoved) != 0 {
				t.Errorf("%s lapsed as %+v and ended as %+v", id, b.did(id, engine.OpLapsed), got)
			}
		}
		for _, id := range ids[:2] {
			if b.runs(id) != "host 1" || b.starts(id, "first") != 1 {
				t.Errorf("%s is with %q while its script still runs", id, b.runs(id))
			}
			write(t, filepath.Join(fl.stage, "open-"+id), "")
		}
		for _, id := range ids[:2] {
			b.until(id+" is over", func() bool { return b.stands(id) != "first" })
			b.startedAgain(id, "host 1", "host 2")
		}
		a.until("nothing is noted any more", func() bool { return a.noted() == 0 })
	})
}

func TestAStepThatWasRefusedWithoutTheLeadIsStartedAgainByWhoeverLeadsNext(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T) (s *site, fl *fleet) {
		s = memorySite(t)
		fl = s.fleet(2, "", map[string]string{"small.toml": onPrime, "rules.toml": onlyRule}, map[string]string{"acts": `echo start $PWD >> $stage/$SATELLE_ITEM
` + awaits("$PWD/../open-$SATELLE_ITEM") + `echo $SATELLE_ITEM > made-$SATELLE_ATTEMPT
git add --all
git commit --quiet -m made
"$SATELLE" ` + actsHere + ` || exit 75
`})
		fl.ready()
		fl.works(fl.hosts[0], "sto_1")
		fl.hosts[0].sentAll()
		return s, fl
	}
	ends := func(m *member, on ...string) {
		m.t.Helper()
		m.until("the step is over", func() bool { return m.stands("sto_1") != "first" })
		m.startedAgain("sto_1", on...)
		it, err := m.item("sto_1")
		must(m.t, err)
		if got := git(m.t, m.child, "log", "--format=", "--name-only", it.Revision.ID); !strings.Contains(got, "made-2") || strings.Contains(got, "made-1") {
			m.t.Errorf("the revision holds what these commits made: %q", got)
		}
	}
	t.Run("lost by silence, and another leads", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s, fl := refused(t)
			a, b := fl.hosts[0], fl.hosts[1]
			a.cutOff()
			s.passes(time.Minute, a)
			b.says("this machine is prime under number")
			b.keepsWorkOf(1, time.Minute)
			event := a.did("sto_1", engine.OpStarted)
			a.opens("sto_1")
			a.until("the attempt has ended there", func() bool { return a.lapsedAs("sto_1", leadMoved) == 1 })
			note := a.runtime(cutFolder, fmt.Sprint(a.cuts()[0].Event)+".json")
			if len(event) != 1 || a.noted() != 1 || !exists(note) {
				t.Errorf("%d notes are kept, and %s is there: %v", a.noted(), note, exists(note))
			}
			if b.runs("sto_1") != "host 1" || b.starts("sto_1", "first") != 1 || len(b.did("sto_1", engine.OpLapsed)) != 0 {
				t.Errorf("the next prime did not wait: the step is with %q", b.runs("sto_1"))
			}
			b.opens("sto_1")
			a.cut.Store(false)
			ends(b, "host 1", "host 2")
			a.until("both hold one ledger, and nothing is noted any more", func() bool { return a.noted() == 0 && slices.Equal(a.events0(), b.events0()) })
			files, err := a.asideFiles()
			must(t, err)
			if len(files) != 1 {
				t.Fatalf("what was set aside is in %v", files)
			}
			data, err := os.ReadFile(files[0])
			must(t, err)
			if !strings.Contains(string(data), engine.OpLapsed) {
				t.Errorf("the end of the attempt is not in what was set aside: %s", data)
			}
			b.until("the ledger names what was set aside", func() bool {
				said := b.asidesOf()
				return len(said) == 1 && said[0].File == files[0]
			})
		})
	})
	t.Run("lost by silence, and the same machine leads again", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s, fl := refused(t)
			a, b := fl.hosts[0], fl.hosts[1]
			b.cutOff()
			a.cutOff()
			s.passes(time.Minute, a, b)
			a.opens("sto_1")
			a.until("the attempt has ended", func() bool { return a.lapsedAs("sto_1", leadMoved) == 1 })
			a.cut.Store(false)
			ends(a, "host 1", "host 1")
			if why := a.passedOver(engine.Action{Item: "sto_1", Step: "first"}, "host 1"); why != "" || a.asideCount() != 0 {
				t.Errorf("the machine is passed over: %q, and %d files are set aside", why, a.asideCount())
			}
		})
	})
	t.Run("another led and went away before it ended the attempt, and serve starts again", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s, fl := refused(t)
			a, b := fl.handsBack()
			a.until("both hold one ledger", func() bool { return slices.Equal(a.events0(), b.events0()) })
			b.cutOff()
			s.memory.LeadEnds(func(_, until time.Time) time.Time { return until.Add(time.Hour) })
			a.opens("sto_1")
			a.until("the end of the attempt is set aside", func() bool { return a.asideCount() == 1 && a.runs("sto_1") == "host 1" })
			if lapsed := a.did("sto_1", engine.OpLapsed); len(lapsed) != 0 || a.noted() != 1 {
				t.Errorf("it lapsed as %+v, and %d notes are kept", lapsed, a.noted())
			}
			a.stop()
			must(t, a.Close())
			f, err := Open(a.Root)
			must(t, err)
			a.Factory = f
			s.silent(2*time.Minute, 2)
			s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now.Add(-time.Minute) })
			a.serve()
			ends(a, "host 1", "host 1")
		})
	})
}
