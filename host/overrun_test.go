package host

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

var (
	besideFlow = "name = \"beside\"\nstart = \"one\"\n[steps.one]\ncommand = \"waits\"\npass = \"two\"\n[steps.two]\ncommand = \"waits\"\npass = \"last\"\n[steps.last]\nend = true\n"
	waitsOpen  = "touch $stage/$SATELLE_ITEM-$SATELLE_STEP\n" + awaits("$stage/open-$SATELLE_ITEM-$SATELLE_STEP")
)

func (w *trial) leftDynamic(number int, less *cloud.Fewer, at time.Time) {
	w.t.Helper()
	text, err := json.Marshal(cloud.Load{At: at, Number: number, Most: number, Why: "it had them", Dynamic: true, Fewer: less})
	must(w.t, err)
	write(w.t, w.runtime(loadFile), string(text))
}

func (m *member) raiseIn(id, workflow string) {
	m.t.Helper()
	must(m.t, m.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
}

func TestAMachineTakesFewerAfterWorkRanOutOfItsLimitBesideOtherWork(t *testing.T) {
	t.Parallel()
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
		"a session": {id: "sto_session", flow: works, of: "one session of step first", most: -1, fewer: true},
		"a gate before the push": {id: "sto_push", flow: guarded, gates: "[gates.clean]\ncommand = \"hangs\"\n" + limit,
			of: "gate clean at step first", most: -1, fewer: true},
		"a step of a factory that keeps places": {id: "sto_kept", flow: step, of: "step first", most: -1, parallel: true, fewer: true},
		"a step beside two others":              {id: "sto_third", flow: step, of: "step first", most: -1, third: true, fewer: true},
		"a step alone":                          {id: "sto_alone", flow: step, most: -1, alone: true},
		"a step on a machine with a number":     {id: "sto_number", flow: step, most: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				stage := t.TempDir()
				script := func(text string) string { return "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + text }
				m := alone(t, map[string]string{"workflows/small.toml": c.flow, "workflows/beside.toml": besideFlow, "workflows/rules.toml": rule + c.gates,
					"scripts/waits": script(waitsOpen), "scripts/hangs": script(hangs), "scripts/make": sameMade,
					"skills/do.md": "Do it.\n", agentsFile: strings.Replace(coder, "5m", "10s", 1)})
				m.stories(c.most)
				if c.parallel {
					m.edit(configFile, "[machine]\n", "[machine]\n[parallel]\nlimit = 4\n")
				}
				m.put(nil)
				taken := 2
				if c.third {
					taken = 3
				}
				m.leftDynamic(taken, nil, time.Now())
				beside := "beside_" + c.id
				runs := func(step string) func() bool {
					return func() bool { return exists(filepath.Join(stage, beside+"-"+step)) }
				}
				opens := func(step string) { write(t, filepath.Join(stage, "open-"+beside+"-"+step), "") }
				m.paused(c.id)
				m.serve()
				if !c.alone {
					m.raiseIn(beside, "beside")
					m.until("work runs beside it", runs("one"))
				}
				if c.third {
					third := "third_" + c.id
					m.raiseIn(third, "beside")
					m.until("a third item runs", func() bool { return exists(filepath.Join(stage, third+"-one")) })
				}
				m.raise(c.id)
				if !c.fewer {
					m.until("its limit runs out", func() bool { return m.itemNow(c.id).Step == "held" && !m.working(c.id) })
					if l := m.kept(); l.Fewer != nil || l.Number != 2 || strings.Contains(l.Why, "takes at most") {
						t.Errorf("the machine takes fewer: %+v", l)
					}
					return
				}
				var l cloud.Load
				m.until("the machine takes fewer", func() bool { l = m.kept(); return l.Fewer != nil })
				ran := cloud.Overran{Item: c.id, Of: c.of, Limit: "10s"}
				if l.Number != taken-1 || l.Fewer.Most != taken-1 || l.By != byOverrun || len(l.Fewer.For) != 1 || l.Fewer.For[0] != ran || !strings.Contains(l.Why, ran.String()) {
					t.Errorf("of the limit that ran out it says %+v with %+v", l, l.Fewer)
				}
				if left := time.Until(l.Fewer.Until); left > 10*time.Second {
					t.Errorf("it takes fewer for %s", left)
				}
				if !c.parallel {
					return
				}
				m.raiseIn("sto_new", "beside")
				opens("one")
				m.until("the item with a place goes on", runs("two"))
				if exists(filepath.Join(stage, "sto_new-one")) && time.Now().Before(l.Fewer.Until) {
					t.Error("another item begins")
				}
			})
		})
	}
}

func TestAMachineThatDoesNotLeadTakesFewerToo(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.items = -1
		fl := s.fleet(2, "", map[string]string{
			"small.toml":  "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"check\"]\npass = \"last\"\n[steps.last]\nend = true\n",
			"beside.toml": besideFlow,
			"rules.toml":  "[gates.check]\ncommand = \"hangs\"\nlimit = \"15s\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		}, map[string]string{"waits": waitsOpen, "hangs": hangs})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		b.stop()
		b.leftDynamic(2, nil, time.Now())
		b.serve()
		a.until("the second has two places", func() bool { o, _ := offered(a.role.known()[1]); return a.role.known()[1].Serves && o.Items == 2 })
		begins := func(id, who string) {
			t.Helper()
			a.raiseIn(id, "beside")
			a.until(id+" runs", func() bool { return exists(filepath.Join(fl.stage, id+"-one")) })
			if at := a.runs(id); at != who {
				t.Fatalf("%s is with %s and not with %s", id, at, who)
			}
		}
		begins("sto_prime", "host 1")
		begins("sto_beside", "host 2")
		a.raise("sto_out")
		a.until("the check runs", func() bool {
			for _, start := range a.did("sto_out", engine.OpStarted) {
				if start.Gate == "check" {
					return start.Worker == "host 2"
				}
			}
			return false
		})
		a.raiseIn("sto_new", "beside")
		var o offer
		a.until("the second offers fewer", func() bool { o, _ = offered(a.role.known()[1]); return o.Load != nil && o.Load.Fewer != nil })
		if o.Items != 1 || o.Load.Fewer.Most != 1 || !strings.Contains(o.Load.Why, "sto_out ran out of the limit of 15s of gate check at step first") {
			t.Errorf("it offers %d by %+v", o.Items, o.Load)
		}
		a.lists("sto_new", func(s Status) []Line { return s.Places }, "m2: it works on 1 of 1 items")
		if begun := a.did("sto_new", engine.OpStarted); len(begun) != 0 {
			t.Errorf("a further story begins beside the other: %+v", begun)
		}
	})
}
