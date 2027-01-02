package work_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func holdsGate(gate string) string {
	return "echo start >> $stage/" + gate + "-$SATELLE_ITEM\n" + hosttest.Awaits("$stage/open-"+gate+"-$SATELLE_ITEM")
}

func TestAMachineStartsNoMoreHeavyGatesThanItsNumberWhicheverStoriesTheyBelongTo(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(hosttest.WithHeavy(`"whole", "other", "light"`, "[machines.attic]\nalias = \"a\"\n"))
	w.Able.Items = 9
	w.SentStories("sto_1", "sto_2", "sto_3")
	hosttest.Must(t, w.TakeSettings(t.Context()))
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, Type: engine.Server}})
	first := w.BeginGate("sto_1", "whole", "host 2")
	w.GoesAs("without a number the gate of another story", w.Gate("sto_2", "whole"), "host 2", "")

	w.Sets("", "heavy_gates=1")
	w.GoesAs("a gate without the mark", w.Gate("sto_2", "light"), "host 2", "")
	w.GoesAs("the gate of another story", w.Gate("sto_2", "whole"), "host 1", "")
	w.GoesAs("another gate of the same story", w.Gate("sto_1", "other"), "host 1", "")
	w.BeginGate("sto_2", "whole", "host 1")
	const both = "m1: it waits for its turn: 1 of 1 heavy gates run there, of sto_2; m2: it waits for its turn: 1 of 1 heavy gates run there, of sto_1"
	third := w.Gate("sto_3", "whole")
	if who, why, full := w.Assign(t.Context(), third); who != "" || why != both || len(full) != 0 {
		t.Errorf("with both at their number the gate goes to %q, and %v are full: %s", who, full, why)
	}
	w.GoesAs("with both at their number a gate without the mark", w.Gate("sto_3", "light"), "host 2", "")

	w.Sets("attic", "heavy_gates=2")
	w.GoesAs("with a higher number of one machine the gate", third, "host 2", "")
	w.Sets("attic", "heavy_gates=")
	w.GoesAs("with the number of all again the gate", third, "", "it waits for its turn")
	hosttest.Must(t, w.Book.Finish(first.Answer(engine.Passed, ""), factory.Satelle))
	w.GoesAs("once one has ended the gate", third, "host 2", "")
}

func TestAHeavyGateThatIsStillBeingStoppedCounts(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(hosttest.WithHeavy(`"whole"`, "heavy_gates = 1\n"))
	w.Able.Items = 9
	w.SentStories("sto_1")
	w.JoinedBy(map[string]factory.Offer{"attic": {Items: 9, Type: engine.Server, Heavy: []string{"sto_8 whole"}}})
	gate := w.Gate("sto_1", "whole")
	w.GoesAs("with one that is stopped on the other machine the gate", gate, "host 1", "")
	h := w.Enter(engine.Action{Item: "sto_9", Gate: "whole", Heavy: true}, cloud.Lease{})
	w.GoesAs("with one that is stopped on each machine the gate", gate, "", "of sto_9; m2: it waits for its turn: 1 of 1 heavy gates run there, of sto_8")
	w.LetGo(h)
	w.GoesAs("once it is gone here the gate", gate, "host 1", "")
}

func TestAHeavyGateStartsWhenAnotherEndsOrTheNumberIsRaised(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 9
	fl := s.Fleet(1, "", map[string]string{"small.toml": hosttest.GatedBy(`"whole"`), "rules.toml": hosttest.HeavyRules},
		map[string]string{"whole": holdsGate("whole"), "other": "", "light": ""})
	fl.Ready()
	a := fl.Hosts[0]
	a.Sets("", "heavy_gates=1")
	a.RaiseAt("sto_1")
	a.Until("the first gate runs", fl.Begun("whole-sto_1"))
	for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
		a.RaiseAt(id)
	}
	hosttest.Must(t, a.Book.Order([]string{"sto_4"}, hosttest.Lead))
	started := func(id string) int { return len(a.Did(id, engine.OpStarted)) }
	const turn = "it waits for its turn: 1 of 1 heavy gates run there, of "
	for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
		a.Waits(id, turn+"sto_1")
		if n := started(id); n != 0 {
			t.Errorf("%s waits for its turn and was started %d times", id, n)
		}
	}

	hosttest.Write(t, filepath.Join(fl.Folder, "open-whole-sto_1"), "")
	a.Until("the first in the order runs", fl.Begun("whole-sto_4"))
	a.Waits("sto_2", turn+"sto_4")
	a.Waits("sto_3", turn+"sto_4")
	var order []string
	for _, e := range a.Events0() {
		if (e.Subject == "sto_1" || e.Subject == "sto_4") && (e.Operation == engine.OpStarted || e.Operation == engine.OpFinished) {
			order = append(order, e.Subject+" "+e.Operation)
		}
	}
	if want := []string{"sto_1 " + engine.OpStarted, "sto_1 " + engine.OpFinished, "sto_4 " + engine.OpStarted}; !slices.Equal(order, want) {
		t.Errorf("the ledger has %q, and not %q", order, want)
	}

	a.Sets("", "heavy_gates=2")
	a.Until("the next one runs beside it", fl.Begun("whole-sto_2"))
	a.Sets("", "heavy_gates=1")
	a.Waits("sto_3", "it waits for its turn: 2 of 1 heavy gates run there, of sto_2, sto_4")
	hosttest.Write(t, filepath.Join(fl.Folder, "open-whole-sto_4"), "")
	a.Until("one of the two has ended", func() bool { return a.Ended("sto_4") })
	a.Waits("sto_3", turn+"sto_2")
	if n := started("sto_3"); n != 0 || a.Runs("sto_2") == "" {
		t.Errorf("under the lower number sto_3 was started %d times, and sto_2 runs on %q", n, a.Runs("sto_2"))
	}
	for _, id := range []string{"sto_2", "sto_3"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-whole-"+id), "")
		a.Until(id+" ends", func() bool { return a.Ended(id) })
	}
}

func TestAGateThatWaitsForItsTurnHoldsNothingBack(t *testing.T) {
	testutil.Beside(t)
	hosttest.Virtually(t, func(t *testing.T) {
		hosttest.RunsAs(t, "glancing", "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		s := hosttest.MemorySite(t)
		s.Items = 2
		flow := func(name, gates string) string {
			return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\ncommand = \"made\"\npass = \"second\"\n[steps.second]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n"
		}
		fl := s.Fleet(1, "[parallel]\nlimit = 2\nwaiting = 1\n", map[string]string{
			"small.toml":      flow("small", `"whole", "light"`),
			"read.toml":       flow("read", `"whole", "light", "glance"`),
			"plain.toml":      "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"held\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"rules.toml":      "[gates.glance]\nreview = \"do\"\nagents = [\"reader\"]\nno_place = true\n" + hosttest.HeavyRules,
			"../skills/do.md": "Do it.\n", "../agents.toml": "[agents.reader]\nprogram = \"claude\"\nmodel = \"glancing\"\nfamily = \"one\"\nlimit = \"1m\"\n",
			"../machines.toml": "max_stories = 2\nheavy_gates = 1\n",
		}, map[string]string{"made": "true\n", "whole": holdsGate("whole"), "held": holdsGate("held"), "other": "", "light": "true\n"})
		fl.Ready()
		a := fl.Hosts[0]
		a.RaiseAt("sto_1")
		a.Until("the first gate runs", fl.Begun("whole-sto_1"))
		for _, c := range []struct {
			id, workflow string
			results      int
		}{{"sto_2", "small", 1}, {"sto_3", "read", 2}} {
			hosttest.Must(t, a.Book.Create(c.id, engine.Created{Title: c.id, Repository: "child", Workflow: c.workflow}, hosttest.Ann))
			a.Until("the gates of "+c.id+" without the mark have passed", func() bool { return a.Results(c.id) == c.results })
			a.Waits(c.id, "it waits for its turn: 1 of 1 heavy gates run there, of sto_1")
		}
		hosttest.Must(t, a.Book.Create("sto_4", engine.Created{Title: "a new one", Repository: "child", Workflow: "plain"}, hosttest.Ann))
		a.Until("a new story starts beside those that wait", fl.Begun("held-sto_4"))
		at := map[string]time.Time{}
		for _, e := range a.Events0() {
			if e.Subject == "sto_2" {
				when, err := time.Parse(time.RFC3339Nano, e.At)
				hosttest.Must(t, err)
				at[e.Operation] = when
			}
		}
		if left := at[engine.OpLeft]; left.IsZero() || !left.Before(at[engine.OpFinished].Add(share.Patient)) {
			t.Errorf("the last gate of sto_2 ended at %s, and its place was given up at %s", at[engine.OpFinished], left)
		}
		if a.Ended("sto_1") {
			t.Error("the first gate has ended")
		}
		for _, name := range []string{"held-sto_4", "whole-sto_1", "whole-sto_2", "whole-sto_3"} {
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+name), "")
		}
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
			a.Until(id+" ends", func() bool { return a.Ended(id) })
		}
	})
}

func TestStatusNamesTheMachinesAndStoriesThatAHeavyGateWaitsFor(t *testing.T) {
	testutil.Beside(t)
	turn := func(id string) string {
		return "it waits for its turn: 1 of 1 heavy gates run there, of " + id
	}
	t.Run("two machines", func(t *testing.T) {
		testutil.Beside(t)
		s := hosttest.NewSite(t, cloudtest.Migrated(t))
		s.Items = 2
		fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.GatedBy(`"whole", "light"`), "rules.toml": hosttest.HeavyRules,
			"../machines.toml": "max_stories = 2\nheavy_gates = 1\n"},
			map[string]string{"whole": holdsGate("whole"), "other": "", "light": "[ $SATELLE_ITEM != sto_3 ] || {\n" + holdsGate("light") + "}\n"})
		fl.Ready()
		a := fl.Hosts[0]
		for _, id := range []string{"sto_1", "sto_2"} {
			a.RaiseAt(id)
			a.Until("the gate of "+id+" runs", fl.Begun("whole-"+id))
		}
		a.RaiseAt("sto_3")
		a.Until("the other gate of the third runs", fl.Begun("light-sto_3"))
		of := map[string]string{a.Runs("sto_1"): "sto_1", a.Runs("sto_2"): "sto_2"}
		a.Waits("sto_3", "m1: "+turn(of["host 1"]), "m2: "+turn(of["host 2"]))
		for _, name := range []string{"whole-sto_1", "whole-sto_2", "whole-sto_3", "light-sto_3"} {
			hosttest.Write(t, filepath.Join(fl.Folder, "open-"+name), "")
		}
		for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
			a.Until(id+" ends", func() bool { return a.Ended(id) })
		}
	})
	t.Run("a machine alone", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.Put(hosttest.WithHeavy(`"whole"`, fmt.Sprintf("[machines.%q]\nheavy_gates = 1\n", factory.Hostname())))
		w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
		w.SentStories("sto_1", "sto_2")
		w.Begin("sto_1", factory.Worker)
		s, err := w.Status(t.Context())
		hosttest.Must(t, err)
		if !slices.ContainsFunc(s.Waits, func(l factory.Line) bool { return l.Item == "sto_2" && l.What == turn("sto_1") }) || len(s.Places) != 0 {
			t.Errorf("sto_2 waits as %+v, and for a place %+v", s.Waits, s.Places)
		}
		hosttest.Must(t, (&hosttest.Member{Trial: w}).TurnsShort(&cloud.Shortage{Measure: factory.FreeMemory, Why: "it is so", Since: time.Now()}))
		s, err = w.Status(t.Context())
		hosttest.Must(t, err)
		if !slices.ContainsFunc(s.Waits, func(l factory.Line) bool {
			return l.Item == "sto_2" && l.What == turn("sto_1")+", and it is short of memory: it is so"
		}) {
			t.Errorf("short of memory, sto_2 waits as %+v, and for a place %+v", s.Waits, s.Places)
		}
	})
}
