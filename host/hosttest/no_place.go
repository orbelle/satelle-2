package hosttest

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

const NoPlace = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nno_place = true\npass = \"last\"\n[steps.last]\nend = true\n"

func (w *Trial) TakesTurns(next, runs engine.Action) {
	w.T.Helper()
	free := w.Occupy(runs)
	if who, why, _ := w.Assign(w.T.Context(), next); who != "" || why != work.AlreadyQuick(next, runs.Item) {
		w.T.Errorf("beside one that no longer counts and still runs it goes to %q: %s", who, why)
	}
	w.WaitsUnderLease(next, free)
	if who, why, _ := w.Assign(w.T.Context(), next); who == "" {
		w.T.Errorf("after the other has ended it goes nowhere: %s", why)
	}
}

func (w *Trial) WaitsUnderLease(next engine.Action, free func()) {
	w.T.Helper()
	got, began := make(chan struct{}), false
	go func() {
		defer close(got)
		_, began = w.GetsPlace(w.T.Context(), next)
	}()
	select {
	case <-got:
		w.T.Error("under a lease it begins although it has to wait")
	case <-time.After(factory.Every / 2):
	}
	free()
	if <-got; !began {
		w.T.Error("under a lease it does not begin when nothing holds it back")
	}
}

func ShortOf(why string) *cloud.Load {
	return &cloud.Load{Number: 9, Most: 9, Short: &cloud.Shortage{Measure: factory.FreeMemory, Why: why, Since: time.Now()}}
}

func (m *Member) TurnsShort(l *cloud.Shortage) error {
	g := &m.Gauge
	g.Mu.Lock()
	defer g.Mu.Unlock()
	now := cloud.Load{Number: 1, Most: 1}
	if g.Last != nil {
		now = *g.Last
	}
	g.Short, g.Eased, now.Short = l, time.Time{}, l
	m.Share.Hurry.Store(true)
	return m.KeepLoad(now)
}

const TheSecret = "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n"

func (s *Site) HoldsUp(limit string) *Fleet {
	s.T.Helper()
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n"
	}
	light := "no_place = true\nlimit = \"" + limit + "\"\n"
	return s.Fleet(2, TheSecret, map[string]string{
		"small.toml":  flow("small", "command = \"slow\"\nsecrets = [\"ONE\"]\n"+light),
		"judged.toml": flow("judged", "command = \"small\"\ngates = [\"slow\"]\n"),
		"pushed.toml": flow("pushed", "command = \"make\"\nbefore_push = [\"clean\"]\n"+light),
		"rules.toml":  "[gates.slow]\ncommand = \"slow\"\nsecrets = [\"ONE\"]\n" + light + "[gates.clean]\ncommand = \"clean\"\n" + OnlyRule,
	}, map[string]string{
		"one":   "while [ -e $stage/shut ]; do sleep 0.1; done\n" + ReadsOne,
		"slow":  "[ ! -s $stage/ran-$SATELLE_ITEM ] || ! kill -0 $(cat $stage/ran-$SATELLE_ITEM) 2>/dev/null || echo $SATELLE_ITEM >> $stage/together\necho $$ >> $stage/ran-$SATELLE_ITEM\n[ ! -e $stage/hangs ] || sleep 300\nwhile [ -e $stage/waits ]; do sleep 0.1; done\n",
		"make":  "echo made > made\ngit add made\ngit commit --quiet -m made\n",
		"clean": "echo judged > $stage/ran-$SATELLE_ITEM\nwhile [ -e $stage/waits ]; do sleep 0.1; done\n",
	})
}

func (fl *Fleet) File(name string) string { return filepath.Join(fl.Folder, name) }

func (fl *Fleet) OnBoth(workflow, gate string) (ids []string) {
	fl.T.Helper()
	a := fl.Hosts[0]
	var who []string
	for _, id := range []string{"sto_" + workflow + "1", "sto_" + workflow + "2"} {
		a.RaiseAs(id, "child", workflow)
		a.Until(id+" is begun", func() bool {
			begun := a.Book.Begun(func(o engine.Action) bool { return o.Item == id && o.Gate == gate })
			if len(begun) != 0 {
				who = append(who, begun[0].Worker)
			}
			return len(begun) != 0
		})
		ids = append(ids, id)
	}
	if slices.Sort(who); !slices.Equal(who, []string{"host 1", "host 2"}) {
		fl.T.Fatalf("%s runs on %q", workflow, who)
	}
	return ids
}

func (fl *Fleet) Pass(ids ...string) {
	fl.T.Helper()
	a := fl.Hosts[0]
	for _, id := range ids {
		a.Until(id+" leaves its step", func() bool { return a.ItemNow(id).Step != "first" })
		if it := a.ItemNow(id); it.Step != "last" {
			fl.T.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
		}
	}
}

func (fl *Fleet) ReportsLate(id string, on *Member, meanwhile func()) {
	fl.T.Helper()
	Write(fl.T, fl.File("waits"), "")
	fl.Hosts[0].RaiseAs(id, "child", "judged")
	on.Until("the gate of "+id+" runs", func() bool { return factory.Exists(fl.File("ran-" + id)) })
	free := on.Steady(id)
	defer free()
	Must(fl.T, os.Remove(fl.File("waits")))
	on.Until("its script has ended", func() bool {
		return slices.ContainsFunc(on.Scripts.List(), func(at factory.ScriptAt) bool { return at.Ended && at.Event == fl.LastStart(id) })
	})
	meanwhile()
}

func (fl *Fleet) LastStart(id string) (event uint64) {
	for _, e := range fl.Hosts[0].Events0() {
		if e.Subject == id && e.Operation == engine.OpStarted {
			event = e.Sequence
		}
	}
	return event
}

func (m *Member) EndsOf(id, gate string) (ends []engine.Result) {
	m.T.Helper()
	return slices.DeleteFunc(ResultsIn(m.T, m.Events0(), id), func(r engine.Result) bool { return r.Gate != gate || r.Reason == "it is so" })
}
