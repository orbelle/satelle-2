package work_test

import (
	"path/filepath"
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

const besideFlow = "name = \"beside\"\nstart = \"one\"\n[steps.one]\ncommand = \"waits\"\npass = \"two\"\n[steps.two]\ncommand = \"waits\"\npass = \"last\"\n[steps.last]\nend = true\n"

const waitsOpen = "touch $stage/$SATELLE_ITEM-$SATELLE_STEP\nwhile [ ! -e $stage/open-$SATELLE_ITEM-$SATELLE_STEP ]; do sleep 0.1; done\n"

const hangs = "exec sleep 300\n"

func TestAMachineTakesFewerAfterWorkRanOutOfItsLimitBesideOtherWork(t *testing.T) {
	testutil.Beside(t)
	const (
		ends  = "pass = \"last\"\n[steps.last]\nend = true\n"
		first = "name = \"small\"\nstart = \"first\"\n[steps.first]\n"
		rule  = "[[workflows.rule]]\nworkflow = \"small\"\n"
		limit = "limit = \"10s\"\n"
		step  = first + "command = \"hangs\"\nstuck = \"held\"\n" + limit + ends + "[steps.held]\npark = true\n"
	)
	for name, c := range map[string]struct {
		id, flow, gates, of string
		most                int
		parallel, alone     bool
		third               bool
		fewer               bool
	}{
		"a gate": {id: "sto_gate", flow: first + "command = \"small\"\ngates = [\"check\"]\n" + ends, gates: "[gates.check]\ncommand = \"hangs\"\n" + limit,
			of: "gate check at step first", most: -1, fewer: true},
		"a step":    {id: "sto_step", flow: step, of: "step first", most: -1, fewer: true},
		"a session": {id: "sto_session", flow: hosttest.Works, of: "one session of step first", most: -1, fewer: true},
		"a gate before the push": {id: "sto_push", flow: hosttest.Guarded, gates: "[gates.clean]\ncommand = \"hangs\"\n" + limit,
			of: "gate clean at step first", most: -1, fewer: true},
		"a step of a factory that keeps places": {id: "sto_kept", flow: step, of: "step first", most: -1, parallel: true, fewer: true},
		"a step beside two others":              {id: "sto_third", flow: step, of: "step first", most: -1, third: true, fewer: true},
		"a step alone":                          {id: "sto_alone", flow: step, most: -1, alone: true},
		"a step on a machine with a number":     {id: "sto_number", flow: step, most: 2},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			stage := t.TempDir()
			script := func(text string) string { return "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + text }
			m := hosttest.Alone(t, map[string]string{"workflows/small.toml": c.flow, "workflows/beside.toml": besideFlow, "workflows/rules.toml": rule + c.gates,
				"scripts/waits": script(waitsOpen), "scripts/hangs": script(hangs), "scripts/make": hosttest.SameMade,
				"skills/do.md": "Do it.\n", factory.AgentsFile: strings.Replace(hosttest.Coder, "5m", "10s", 1)})
			m.Stories(c.most)
			if c.parallel {
				m.Edit(factory.ConfigFile, "[machine]\n", "[machine]\n[parallel]\nlimit = 4\n")
			}
			m.Put(nil)
			taken := 2
			if c.third {
				taken = 3
			}
			m.LeftDynamic(taken, nil, time.Now())
			beside := "beside_" + c.id
			runs := func(step string) func() bool {
				return func() bool { return factory.Exists(filepath.Join(stage, beside+"-"+step)) }
			}
			opens := func(step string) { hosttest.Write(t, filepath.Join(stage, "open-"+beside+"-"+step), "") }
			m.Paused(c.id)
			m.ServeNow()
			if !c.alone {
				m.RaiseIn(beside, "beside")
				m.Until("work runs beside it", runs("one"))
			}
			if c.third {
				third := "third_" + c.id
				m.RaiseIn(third, "beside")
				m.Until("a third item runs", func() bool { return factory.Exists(filepath.Join(stage, third+"-one")) })
			}
			m.RaiseAt(c.id)
			if !c.fewer {
				m.Until("its limit runs out", func() bool { return m.ItemNow(c.id).Step == "held" && !m.Working(c.id) })
				if l := m.Kept(); l.Fewer != nil || l.Number != 2 || strings.Contains(l.Why, "takes at most") {
					t.Errorf("the machine takes fewer: %+v", l)
				}
				return
			}
			var l cloud.Load
			m.Until("the machine takes fewer", func() bool { l = m.Kept(); return l.Fewer != nil })
			ran := cloud.Overran{Item: c.id, Of: c.of, Limit: "10s"}
			if l.Number != taken-1 || l.Fewer.Most != taken-1 || l.By != work.ByOverrun || len(l.Fewer.For) != 1 || l.Fewer.For[0] != ran || !strings.Contains(l.Why, ran.String()) {
				t.Errorf("of the limit that ran out it says %+v with %+v", l, l.Fewer)
			}
			if left := time.Until(l.Fewer.Until); left > 10*time.Second {
				t.Errorf("it takes fewer for %s", left)
			}
			if !c.parallel {
				return
			}
			m.RaiseIn("sto_new", "beside")
			opens("one")
			m.Until("the item with a place goes on", runs("two"))
			if factory.Exists(filepath.Join(stage, "sto_new-one")) && time.Now().Before(l.Fewer.Until) {
				t.Error("another item begins")
			}
		})
	}
}

func TestAMachineThatDoesNotLeadTakesFewerToo(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = -1
	fl := s.Fleet(2, "", map[string]string{
		"small.toml":  "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"check\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"beside.toml": besideFlow,
		"rules.toml":  "[gates.check]\ncommand = \"hangs\"\nlimit = \"15s\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"waits": waitsOpen, "hangs": hangs})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	b.Stop()
	b.LeftDynamic(2, nil, time.Now())
	b.ServeNow()
	a.Until("the second has two places", func() bool {
		o, _ := factory.Offered(a.Role.Known()[1])
		return a.Role.Known()[1].Serves && o.Items == 2
	})
	begins := func(id, who string) {
		t.Helper()
		a.RaiseIn(id, "beside")
		a.Until(id+" runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, id+"-one")) })
		if at := a.Runs(id); at != who {
			t.Fatalf("%s is with %s and not with %s", id, at, who)
		}
	}
	begins("sto_prime", "host 1")
	begins("sto_beside", "host 2")
	a.RaiseAt("sto_out")
	a.Until("the check runs", func() bool {
		for _, start := range a.Did("sto_out", engine.OpStarted) {
			if start.Gate == "check" {
				return start.Worker == "host 2"
			}
		}
		return false
	})
	a.RaiseIn("sto_new", "beside")
	var o factory.Offer
	a.Until("the second offers fewer", func() bool { o, _ = factory.Offered(a.Role.Known()[1]); return o.Load != nil && o.Load.Fewer != nil })
	if o.Items != 1 || o.Load.Fewer.Most != 1 || !strings.Contains(o.Load.Why, "sto_out ran out of the limit of 15s of gate check at step first") {
		t.Errorf("it offers %d by %+v", o.Items, o.Load)
	}
	a.Lists("sto_new", func(s work.Status) []factory.Line { return s.Places }, "m2: it works on 1 of 1 items")
	if begun := a.Did("sto_new", engine.OpStarted); len(begun) != 0 {
		t.Errorf("a further story begins beside the other: %+v", begun)
	}
}
