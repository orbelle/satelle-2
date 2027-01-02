package host

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const heavyRules = "[gates.whole]\ncommand = \"whole\"\nheavy = true\n[gates.other]\ncommand = \"other\"\nheavy = true\n[gates.light]\ncommand = \"light\"\n" + onlyRule

func gatedBy(gates string) string {
	return "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n"
}

func withHeavy(gates, machines string) map[string]string {
	files := map[string]string{"workflows/small.toml": gatedBy(gates), "workflows/rules.toml": heavyRules, machinesFile: "max_stories = 9\n" + machines}
	for _, name := range []string{"whole", "other", "light"} {
		files["scripts/"+name] = "#!/bin/sh\n"
	}
	return files
}

func holdsGate(gate string) string {
	return "echo start >> $stage/" + gate + "-$SATELLE_ITEM\n" + awaits("$stage/open-"+gate+"-$SATELLE_ITEM")
}

func (w *trial) sentStories(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.story(id, "child")
		must(w.t, w.Book.Revise(id, w.revision(id), ann))
		w.pushes(id, w.revision(id).ID)
	}
}

func (fl *fleet) begun(name string) func() bool {
	return func() bool { return exists(filepath.Join(fl.stage, name)) }
}

func TestAMachineStartsNoMoreHeavyGatesThanItsNumberWhicheverStoriesTheyBelongTo(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(withHeavy(`"whole", "other", "light"`, "[machines.attic]\nalias = \"a\"\n"))
	w.able.items = 9
	w.sentStories("sto_1", "sto_2", "sto_3")
	must(t, w.takeSettings(t.Context()))
	w.joinedBy(map[string]offer{"attic": {Items: 9, Type: engine.Server}})
	first := w.beginGate("sto_1", "whole", "host 2")
	w.goes("without a number the gate of another story", w.gate("sto_2", "whole"), "host 2", "")

	w.sets("", "heavy_gates=1")
	w.goes("a gate without the mark", w.gate("sto_2", "light"), "host 2", "")
	w.goes("the gate of another story", w.gate("sto_2", "whole"), "host 1", "")
	w.goes("another gate of the same story", w.gate("sto_1", "other"), "host 1", "")
	w.beginGate("sto_2", "whole", "host 1")
	const both = "m1: it waits for its turn: 1 of 1 heavy gates run there, of sto_2; m2: it waits for its turn: 1 of 1 heavy gates run there, of sto_1"
	third := w.gate("sto_3", "whole")
	if who, why, full := w.assign(t.Context(), third); who != "" || why != both || len(full) != 0 {
		t.Errorf("with both at their number the gate goes to %q, and %v are full: %s", who, full, why)
	}
	w.goes("with both at their number a gate without the mark", w.gate("sto_3", "light"), "host 2", "")

	w.sets("attic", "heavy_gates=2")
	w.goes("with a higher number of one machine the gate", third, "host 2", "")
	w.sets("attic", "heavy_gates=")
	w.goes("with the number of all again the gate", third, "", "it waits for its turn")
	must(t, w.Book.Finish(first.Answer(engine.Passed, ""), satelle))
	w.goes("once one has ended the gate", third, "host 2", "")
}

func TestAHeavyGateThatIsStillBeingStoppedCounts(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(withHeavy(`"whole"`, "heavy_gates = 1\n"))
	w.able.items = 9
	w.sentStories("sto_1")
	w.joinedBy(map[string]offer{"attic": {Items: 9, Type: engine.Server, Heavy: []string{"sto_8 whole"}}})
	gate := w.gate("sto_1", "whole")
	w.goes("with one that is stopped on the other machine the gate", gate, "host 1", "")
	h := w.enter(engine.Action{Item: "sto_9", Gate: "whole", Heavy: true}, cloud.Lease{})
	w.goes("with one that is stopped on each machine the gate", gate, "", "of sto_9; m2: it waits for its turn: 1 of 1 heavy gates run there, of sto_8")
	w.letGo(h)
	w.goes("once it is gone here the gate", gate, "host 1", "")
}

func TestAHeavyGateStartsWhenAnotherEndsOrTheNumberIsRaised(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.items = 9
		fl := s.fleet(1, "", map[string]string{"small.toml": gatedBy(`"whole"`), "rules.toml": heavyRules},
			map[string]string{"whole": holdsGate("whole"), "other": "", "light": ""})
		fl.ready()
		a := fl.hosts[0]
		a.sets("", "heavy_gates=1")
		a.raise("sto_1")
		a.until("the first gate runs", fl.begun("whole-sto_1"))
		for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
			a.raise(id)
		}
		must(t, a.Book.Order([]string{"sto_4"}, lead))
		started := func(id string) int { return len(a.did(id, engine.OpStarted)) }
		const turn = "it waits for its turn: 1 of 1 heavy gates run there, of "
		for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
			a.waits(id, turn+"sto_1")
			if n := started(id); n != 0 {
				t.Errorf("%s waits for its turn and was started %d times", id, n)
			}
		}

		write(t, filepath.Join(fl.stage, "open-whole-sto_1"), "")
		a.until("the first in the order runs", fl.begun("whole-sto_4"))
		a.waits("sto_2", turn+"sto_4")
		a.waits("sto_3", turn+"sto_4")
		var order []string
		for _, e := range a.events0() {
			if (e.Subject == "sto_1" || e.Subject == "sto_4") && (e.Operation == engine.OpStarted || e.Operation == engine.OpFinished) {
				order = append(order, e.Subject+" "+e.Operation)
			}
		}
		if want := []string{"sto_1 " + engine.OpStarted, "sto_1 " + engine.OpFinished, "sto_4 " + engine.OpStarted}; !slices.Equal(order, want) {
			t.Errorf("the ledger has %q, and not %q", order, want)
		}

		a.sets("", "heavy_gates=2")
		a.until("the next one runs beside it", fl.begun("whole-sto_2"))
		a.sets("", "heavy_gates=1")
		a.waits("sto_3", "it waits for its turn: 2 of 1 heavy gates run there, of sto_2, sto_4")
		write(t, filepath.Join(fl.stage, "open-whole-sto_4"), "")
		a.until("one of the two has ended", func() bool { return a.ended("sto_4") })
		a.waits("sto_3", turn+"sto_2")
		if n := started("sto_3"); n != 0 || a.runs("sto_2") == "" {
			t.Errorf("under the lower number sto_3 was started %d times, and sto_2 runs on %q", n, a.runs("sto_2"))
		}
		for _, id := range []string{"sto_2", "sto_3"} {
			write(t, filepath.Join(fl.stage, "open-whole-"+id), "")
			a.until(id+" ends", func() bool { return a.ended(id) })
		}
	})
}

func TestAGateThatWaitsForItsTurnHoldsNothingBack(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		runsAs(t, "glancing", "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		s := memorySite(t)
		s.items = 2
		flow := func(name, gates string) string {
			return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\ncommand = \"made\"\npass = \"second\"\n[steps.second]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n"
		}
		fl := s.fleet(1, "[parallel]\nlimit = 2\nwaiting = 1\n", map[string]string{
			"small.toml":      flow("small", `"whole", "light"`),
			"read.toml":       flow("read", `"whole", "light", "glance"`),
			"plain.toml":      "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"held\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"rules.toml":      "[gates.glance]\nreview = \"do\"\nagents = [\"reader\"]\nno_place = true\n" + heavyRules,
			"../skills/do.md": "Do it.\n", "../agents.toml": "[agents.reader]\nprogram = \"claude\"\nmodel = \"glancing\"\nfamily = \"one\"\nlimit = \"1m\"\n",
			"../machines.toml": "max_stories = 2\nheavy_gates = 1\n",
		}, map[string]string{"made": "true\n", "whole": holdsGate("whole"), "held": holdsGate("held"), "other": "", "light": "true\n"})
		fl.ready()
		a := fl.hosts[0]
		a.raise("sto_1")
		a.until("the first gate runs", fl.begun("whole-sto_1"))
		for _, c := range []struct {
			id, workflow string
			results      int
		}{{"sto_2", "small", 1}, {"sto_3", "read", 2}} {
			must(t, a.Book.Create(c.id, engine.Created{Title: c.id, Repository: "child", Workflow: c.workflow}, ann))
			a.until("the gates of "+c.id+" without the mark have passed", func() bool { return a.results(c.id) == c.results })
			a.waits(c.id, "it waits for its turn: 1 of 1 heavy gates run there, of sto_1")
		}
		must(t, a.Book.Create("sto_4", engine.Created{Title: "a new one", Repository: "child", Workflow: "plain"}, ann))
		a.until("a new story starts beside those that wait", fl.begun("held-sto_4"))
		at := map[string]time.Time{}
		for _, e := range a.events0() {
			if e.Subject == "sto_2" {
				when, err := time.Parse(time.RFC3339Nano, e.At)
				must(t, err)
				at[e.Operation] = when
			}
		}
		if left := at[engine.OpLeft]; left.IsZero() || !left.Before(at[engine.OpFinished].Add(patient)) {
			t.Errorf("the last gate of sto_2 ended at %s, and its place was given up at %s", at[engine.OpFinished], left)
		}
		if a.ended("sto_1") {
			t.Error("the first gate has ended")
		}
		for _, name := range []string{"held-sto_4", "whole-sto_1", "whole-sto_2", "whole-sto_3"} {
			write(t, filepath.Join(fl.stage, "open-"+name), "")
		}
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
			a.until(id+" ends", func() bool { return a.ended(id) })
		}
	})
}

func TestStatusNamesTheMachinesAndStoriesThatAHeavyGateWaitsFor(t *testing.T) {
	t.Parallel()
	turn := func(id string) string {
		return "it waits for its turn: 1 of 1 heavy gates run there, of " + id
	}
	t.Run("two machines", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			s := memorySite(t)
			s.items = 2
			fl := s.fleet(2, "", map[string]string{"small.toml": gatedBy(`"whole", "light"`), "rules.toml": heavyRules,
				"../machines.toml": "max_stories = 2\nheavy_gates = 1\n"},
				map[string]string{"whole": holdsGate("whole"), "other": "", "light": "[ $SATELLE_ITEM != sto_3 ] || {\n" + holdsGate("light") + "}\n"})
			fl.ready()
			a := fl.hosts[0]
			for _, id := range []string{"sto_1", "sto_2"} {
				a.raise(id)
				a.until("the gate of "+id+" runs", fl.begun("whole-"+id))
			}
			a.raise("sto_3")
			a.until("the other gate of the third runs", fl.begun("light-sto_3"))
			of := map[string]string{a.runs("sto_1"): "sto_1", a.runs("sto_2"): "sto_2"}
			a.waits("sto_3", "m1: "+turn(of["host 1"]), "m2: "+turn(of["host 2"]))
			for _, name := range []string{"whole-sto_1", "whole-sto_2", "whole-sto_3", "light-sto_3"} {
				write(t, filepath.Join(fl.stage, "open-"+name), "")
			}
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				a.until(id+" ends", func() bool { return a.ended(id) })
			}
		})
	})
	t.Run("a machine alone", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			w := newSmall(t)
			w.put(withHeavy(`"whole"`, fmt.Sprintf("[machines.%q]\nheavy_gates = 1\n", hostname())))
			w.parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
			w.sentStories("sto_1", "sto_2")
			w.begin("sto_1", worker)
			s, err := w.Status(t.Context())
			must(t, err)
			if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == "sto_2" && l.What == turn("sto_1") }) || len(s.Places) != 0 {
				t.Errorf("sto_2 waits as %+v, and for a place %+v", s.Waits, s.Places)
			}
			must(t, (&member{trial: w}).turnsShort(&cloud.Shortage{Measure: freeMemory, Why: "it is so", Since: time.Now()}))
			s, err = w.Status(t.Context())
			must(t, err)
			if !slices.ContainsFunc(s.Waits, func(l Line) bool {
				return l.Item == "sto_2" && l.What == turn("sto_1")+", and it is short of memory: it is so"
			}) {
				t.Errorf("short of memory, sto_2 waits as %+v, and for a place %+v", s.Waits, s.Places)
			}
		})
	})
}
