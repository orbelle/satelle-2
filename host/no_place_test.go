package host

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

const noPlace = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nno_place = true\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAStepThatNeedsNoPlaceRunsOnAFullMachineAndItsItemThenWaitsForOne(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"quick.toml": "name = \"quick\"\nstart = \"apply\"\n[steps.apply]\ncommand = \"apply\"\nprime = true\nno_place = true\npass = \"long\"\n[steps.long]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml": "[[workflows.rule]]\ncategory = \"quick\"\nworkflow = \"quick\"\n" + onlyRule,
	}, map[string]string{"hold": hold, "apply": "echo $SATELLE_ITEM >> $stage/applied\n"})
	fl.bothWork()
	a := fl.hosts[0]
	a.raise("sto_3")
	a.lists("sto_3", func(s Status) []Line { return s.Places }, "(machine 1): this machine works on 1 of 1 items")
	must(t, a.Book.Create("sto_4", engine.Created{Title: "quick", Repository: "child", Category: "quick"}, ann))
	a.until("the step is done", func() bool { return exists(filepath.Join(fl.stage, "applied")) })
	a.lists("sto_4", func(s Status) []Line { return s.Places }, "(machine 1): this machine works on 1 of 1 items", "(machine 2): it works on 1 of 1 items")
	if one, two := a.runs("sto_1"), a.runs("sto_2"); one != "host 1" || two != "host 2" {
		t.Errorf("the long stories run on %q and %q", one, two)
	}
	if begun := a.did("sto_4", engine.OpStarted); len(begun) != 1 || begun[0].Step != "apply" || begun[0].Worker != "host 1" {
		t.Errorf("begun is %+v", begun)
	}
	fl.open("sto_1")
	a.until("the next step has the place", func() bool { return exists(filepath.Join(fl.stage, "sto_4")) })
	fl.open("sto_2", "sto_3", "sto_4")
}

func TestNothingThatFillsAMachineHoldsBackAStepThatNeedsNoPlace(t *testing.T) {
	ownFolder(t)
	proc(t)
	write(t, filepath.Join(procDir, "pressure", "cpu"), "some avg10=41.50 avg60=1.00 avg300=0.00 total=1\n")
	works := func(w *trial) { w.count("sto_2", 1); w.count("sto_3", 1) }
	for _, c := range []struct {
		name, config string
		other        offer
		prime        bool
		fills        func(*trial)
		why, who     string
	}{
		{"the number of items", "", offer{Items: 9}, true, works, "this machine works on 2 of 2 items", "host 1"},
		{"the pressure", "[machine.pressure]\ncpu = 30\n", offer{Items: 9}, true, func(*trial) {}, "this machine is under pressure", "host 1"},
		{"the limit of the factory", "[parallel]\nlimit = 2\n", offer{Items: 9}, true, works, "the factory works on 2 of 2 items", "host 1"},
		{"another factory", "", offer{Items: 9}, true, func(w *trial) {
			p := &places{}
			must(t, p.joins([]string{w.Root, "other"}, time.Now()))
			must(t, p.says("other", func() atHand { return atHand{busy: []string{"one", "two"}, own: 2, most: 2} }, time.Now()))
			for _, item := range []string{"one", "two"} {
				_, err := p.begins("other", item, time.Now(), func() (bool, error) { return true, nil })
				must(t, err)
			}
			w.lentBy(p)
		}, "the places of this machine are taken: it has 2, this factory holds 0 and others hold 2", "host 1"},
		{"the load of another machine", "", offer{Items: 1, Full: "pressed"}, false, works, "pressed", "host 2"},
	} {
		w := newSmall(t)
		if c.config != "" {
			w.parallel("items = 2\n", "items = 2\n"+c.config)
		} else {
			w.apply()
		}
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		w.two(c.other)
		c.fills(w)
		a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Prime: c.prime}
		if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.Contains(why, c.why) {
			t.Errorf("%s: work that needs a place goes to %q: %s", c.name, who, why)
		}
		a.NoPlace = true
		if who, why, full := w.assign(t.Context(), a); who != c.who || len(full) != 0 {
			t.Errorf("%s: work that needs none goes to %q and not to %s, and %v are full: %s", c.name, who, c.who, full, why)
		}
		program, err := os.Executable()
		must(t, err)
		sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
		must(t, err)
		if began, err := sh.loop.Starts(a, c.who, func() (bool, error) { return true, nil }); !began || err != nil {
			t.Errorf("%s: work that needs no place is given out and not begun: %v", c.name, err)
		}
	}

	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n" + onlyRule})
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	w.two(offer{Items: 9})
	w.begin("sto_2", "host 1")
	a := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Prime: true, NoPlace: true}
	if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.Contains(why, "group heavy has 1 of 1 items on this machine") {
		t.Errorf("past a full group it goes to %q: %s", who, why)
	}
}

func TestAMachineRunsOneStepWithoutAPlaceAtATime(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"small.toml": strings.Replace(noPlace, "command = \"small\"", "command = \"hold\"\nlimit = \"1h\"", 1), "rules.toml": onlyRule}, map[string]string{"hold": hold})
	fl.bothWork()
	a := fl.hosts[0]
	a.raise("sto_3")
	a.waits("sto_3", "(machine 1): "+alreadyQuick("sto_1"), "(machine 2): "+alreadyQuick("sto_2"))
	if begun := a.did("sto_3", engine.OpStarted); len(begun) != 0 {
		t.Errorf("a third one is begun beside the others: %+v", begun)
	}
	fl.open("sto_1")
	a.until("the next one has its turn", func() bool { return exists(filepath.Join(fl.stage, "sto_3")) })
	if who := a.runs("sto_3"); who != "host 1" {
		t.Errorf("it runs on %s", who)
	}
	fl.open("sto_2", "sto_3")

	w := newSmall(t)
	w.apply()
	w.checkPasses()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	next := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, NoPlace: true}
	free := w.occupy(engine.Action{Item: "sto_2", Step: "first", Kind: engine.KindCommand, NoPlace: true})
	if who, why, _ := w.assign(t.Context(), next); who != "" || why != alreadyQuick("sto_2") {
		t.Errorf("beside one that no longer counts and still runs it goes to %q: %s", who, why)
	}
	got, began := make(chan struct{}), false
	go func() {
		defer close(got)
		began = w.getsPlace(t.Context(), next)
	}()
	select {
	case <-got:
		t.Error("under a lease it begins beside one that still runs")
	case <-time.After(every / 2):
	}
	free()
	if <-got; !began {
		t.Error("under a lease it does not begin when the other has ended")
	}
	if who, why, _ := w.assign(t.Context(), next); who == "" {
		t.Errorf("after the other has ended it goes nowhere: %s", why)
	}
}

func (w *trial) seeksForThird(flow string) bool {
	w.t.Helper()
	w.put(map[string]string{"workflows/small.toml": flow})
	w.role.hires = true
	w.two(offer{Items: 1})
	for i := range 3 {
		id := fmt.Sprintf("sto_%d", i+1)
		must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		w.pushed.Store(id, "")
	}
	w.begin("sto_1", "host 1")
	w.begin("sto_2", "host 2")
	due, err := w.Book.Due()
	must(w.t, err)
	a := due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_3" })]
	who, why, _ := w.assign(w.t.Context(), a)
	if who != "" {
		w.t.Fatalf("the third goes to %s", who)
	}
	w.seeks(w.t.Context(), a, who, why)
	_, sought := w.remotes.sought.Load(pieceOf(a))
	return sought
}
