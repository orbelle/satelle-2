package work_test

import (
	"cmp"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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

const readers = hosttest.Coder + "[agents.other]\nprogram = \"claude\"\nmodel = \"coder\"\nfamily = \"one\"\nlimit = \"5m\"\n" +
	"[agents.pair]\nprogram = \"claude\"\nmodel = \"coder\"\nfamily = \"one\"\nlimit = \"5m\"\nat_once = 2\n"

func lightWork(item string) map[string]engine.Action {
	return map[string]engine.Action{
		"the command of a step": {Item: item, Step: "first", Kind: engine.KindCommand},
		"the command of a gate": {Item: item, Step: "first", Kind: engine.KindCommand, Gate: "seen"},
		"the script ask":        {Item: item, Step: "first", Kind: engine.KindAsk, Gate: "asked"},
		"the agent of a step":   {Item: item, Step: "first", Kind: engine.KindAgent, Agent: "coder"},
		"a review":              {Item: item, Step: "first", Kind: engine.KindCold, Agent: "coder", Gate: "read"},
	}
}

func TestAStepThatNeedsNoPlaceRunsOnAFullMachineAndItsItemThenWaitsForOne(t *testing.T) {
	testutil.Beside(t)
	hosttest.RunsAs(t, "light-reader", "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{
		"small.toml":      "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"quick.toml":      "name = \"quick\"\nstart = \"look\"\n[steps.look]\nagent = \"reader\"\nskill = \"do\"\nno_place = true\npass = \"apply\"\n[steps.apply]\ncommand = \"apply\"\nprime = true\nno_place = true\ngates = [[\"light\", \"glance\"]]\npass = \"long\"\n[steps.long]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"rules.toml":      "[[workflows.rule]]\ncategory = \"quick\"\nworkflow = \"quick\"\n[gates.light]\ncommand = \"light\"\nno_place = true\n[gates.glance]\nreview = \"do\"\nagents = [\"reader\"]\nno_place = true\n" + hosttest.OnlyRule,
		"../skills/do.md": "Do it.\n", "../agents.toml": "[agents.reader]\nprogram = \"claude\"\nmodel = \"light-reader\"\nfamily = \"one\"\nlimit = \"1m\"\n",
	}, map[string]string{"hold": hosttest.Hold, "apply": "echo $SATELLE_ITEM >> $stage/applied\n", "light": "true\n"})
	fl.BothWork()
	a := fl.Hosts[0]
	a.RaiseAt("sto_3")
	a.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "m1: this machine works on 1 of 1 items")
	hosttest.Must(t, a.Book.Create("sto_4", engine.Created{Title: "quick", Repository: "child", Category: "quick"}, hosttest.Ann))
	a.Until("the step is done", func() bool { return factory.Exists(filepath.Join(fl.Folder, "applied")) })
	a.Lists("sto_4", func(s work.Status) []factory.Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it works on 1 of 1 items")
	if one, two := a.Runs("sto_1"), a.Runs("sto_2"); one != "host 1" || two != "host 2" {
		t.Errorf("the long stories run on %q and %q", one, two)
	}
	var begun []string
	for _, b := range a.Did("sto_4", engine.OpStarted) {
		if begun = append(begun, b.Step+" "+b.Gate); b.Step == "apply" && b.Gate == "" && b.Worker != "host 1" {
			t.Errorf("the step for the prime runs on %s", b.Worker)
		}
	}
	slices.Sort(begun)
	if want := []string{"apply ", "apply glance", "apply light", "look "}; !slices.Equal(begun, want) {
		t.Errorf("begun is %q and not %q", begun, want)
	}
	fl.OpenItem("sto_1")
	a.Until("the next step has the place", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_4")) })
	fl.OpenItem("sto_2", "sto_3", "sto_4")
}

func TestAGatePutsItsQuestionOnAMachineThatIsFull(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "[steps.last]\nend = true\n"
	}
	fl := s.Fleet(1, "[parallel]\nlimit = 1\n", map[string]string{
		"small.toml":  flow("small", "command = \"hold\"\npass = \"last\"\n"),
		"needs.toml":  flow("needs", "needs = [\"asked\"]\ncommand = \"hold\"\npass = \"last\"\n"),
		"gates.toml":  flow("gates", "gates = [\"asked\"]\npass = \"last\"\n"),
		"routed.toml": flow("routed", "[[route]]\nfrom = [\"first\"]\nto = \"last\"\ngates = [\"asked\"]\n"),
		"rules.toml":  "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\napart = true\nlimit = \"1h\"\n" + hosttest.OnlyRule,
	}, map[string]string{"hold": hosttest.Hold,
		"send":  "echo start >> $stage/asked-$SATELLE_ITEM\nwhile [ ! -e $stage/sent-$SATELLE_ITEM ]; do sleep 0.1; done\n",
		"reply": "[ -e $stage/answer ] || exit 75\n"})
	fl.Ready()
	a := fl.Hosts[0]
	full := func(id string) {
		t.Helper()
		a.Lists(id, func(s work.Status) []factory.Line { return s.Places }, "works on 1 of 1 items")
	}
	a.RaiseAt("sto_1")
	a.Until("the first story works", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
	a.RaiseAt("sto_2")
	full("sto_2")
	for i, name := range []string{"needs", "gates", "routed"} {
		hosttest.Must(t, a.Book.Create(name, engine.Created{Title: name, Repository: "child", Workflow: name}, hosttest.Ann))
		if name == "routed" {
			hosttest.Must(t, a.Book.Move(name, "last", "", "", hosttest.Ann))
		}
		a.Until(name+" is asked", func() bool { return factory.Exists(filepath.Join(fl.Folder, "asked-"+name)) })
		full("sto_2")
		if i == 0 {
			hosttest.Must(t, a.Book.Create("next", engine.Created{Title: "next", Repository: "child", Workflow: "gates"}, hosttest.Ann))
			a.Waits("next", work.AlreadyQuick(engine.Action{}, name))
			hosttest.Write(t, filepath.Join(fl.Folder, "sent-next"), "")
		}
		if a.Ended("sto_1") || a.Runs("sto_1") != "host 1" {
			t.Errorf("the first story does not work while %s is asked", name)
		}
		hosttest.Write(t, filepath.Join(fl.Folder, "sent-"+name), "")
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "answer"), "")
	for _, name := range []string{"next", "gates", "routed"} {
		a.Until(name+" ends", func() bool { return a.Ended(name) })
	}
	full("needs")
	fl.OpenItem("sto_1", "sto_2", "needs")
}

func TestNothingThatFillsAMachineHoldsBackAStepThatNeedsNoPlace(t *testing.T) {
	hosttest.OwnFolder(t)
	works := func(w *hosttest.Trial) { w.Count("sto_2", 1); w.Count("sto_3", 1) }
	for _, c := range []struct {
		name, config string
		other        factory.Offer
		prime        bool
		fills        func(*hosttest.Trial)
		why, who     string
	}{
		{"the number of items", "", factory.Offer{Items: 9}, true, works, "this machine works on 2 of 2 items", "host 1"},
		{"the limit of the factory", "[parallel]\nlimit = 2\n", factory.Offer{Items: 9}, true, works, "the factory works on 2 of 2 items", "host 1"},
		{"another factory", "", factory.Offer{Items: 9}, true, func(w *hosttest.Trial) {
			p := &factory.Places{}
			hosttest.Must(t, p.Joins([]string{w.Root, "other"}, time.Now()))
			hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: []string{"one", "two"}, Own: 2, Most: 2} }, time.Now()))
			for _, item := range []string{"one", "two"} {
				_, err := p.Begins("other", item, time.Now(), func() (bool, error) { return true, nil })
				hosttest.Must(t, err)
			}
			w.LentBy(p)
		}, "the places of this machine are taken: it has 2, this factory holds 0 and others hold 2", "host 1"},
		{"the load of another machine", "", factory.Offer{Items: 1, Full: "pressed"}, false, works, "pressed", "host 2"},
	} {
		w := hosttest.NewSmall(t)
		w.Put(map[string]string{factory.AgentsFile: readers})
		if c.config != "" {
			w.Parallel("[machine]\n", "[machine]\n"+c.config)
		}
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
		c.other.Has = []string{factory.AgentOf("coder")}
		w.Two(c.other)
		c.fills(w)
		program, err := os.Executable()
		hosttest.Must(t, err)
		sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
		hosttest.Must(t, err)
		for what, a := range lightWork("sto_1") {
			a.Prime = c.prime
			if who, why, _ := w.Assign(t.Context(), a); who != "" || !strings.Contains(why, c.why) {
				t.Errorf("%s: %s that needs a place goes to %q: %s", c.name, what, who, why)
			}
			a.NoPlace = true
			if who, why, full := w.Assign(t.Context(), a); who != c.who || len(full) != 0 {
				t.Errorf("%s: %s that needs none goes to %q and not to %s, and %v are full: %s", c.name, what, who, c.who, full, why)
			}
			if began, err := sh.Loop.Starts(a, c.who, func() (bool, error) { return true, nil }); !began || err != nil {
				t.Errorf("%s: %s that needs no place is given out and not begun: %v", c.name, what, err)
			}
		}
	}

	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.AgentsFile: readers, "workflows/rules.toml": "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n" + hosttest.OnlyRule})
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	w.Two(factory.Offer{Items: 9, Has: []string{factory.AgentOf("coder")}})
	w.Begin("sto_2", "host 1")
	for what, a := range lightWork("sto_1") {
		a.Prime, a.NoPlace = true, true
		if who, why, _ := w.Assign(t.Context(), a); who != "" || !strings.Contains(why, "group heavy has 1 of 1 items on this machine") {
			t.Errorf("past a full group %s goes to %q: %s", what, who, why)
		}
	}
}

func TestAMachineRunsOneStepWithoutAPlaceAtATime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": strings.Replace(hosttest.NoPlace, "command = \"small\"", "command = \"hold\"\nlimit = \"1h\"", 1), "rules.toml": hosttest.OnlyRule}, map[string]string{"hold": hosttest.Hold})
	fl.BothWork()
	a := fl.Hosts[0]
	a.RaiseAt("sto_3")
	a.Waits("sto_3", "m1: "+work.AlreadyQuick(engine.Action{}, "sto_1"), "m2: "+work.AlreadyQuick(engine.Action{}, "sto_2"))
	if begun := a.Did("sto_3", engine.OpStarted); len(begun) != 0 {
		t.Errorf("a third one is begun beside the others: %+v", begun)
	}
	fl.OpenItem("sto_1")
	a.Until("the next one has its turn", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_3")) })
	if who := a.Runs("sto_3"); who != "host 1" {
		t.Errorf("it runs on %s", who)
	}
	fl.OpenItem("sto_2", "sto_3")

	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.CheckPasses()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	step, gate := lightWork("sto_1")["the command of a step"], lightWork("sto_1")["the command of a gate"]
	for _, c := range []struct{ next, runs engine.Action }{{step, step}, {gate, step}, {step, gate}} {
		c.next.NoPlace, c.runs.NoPlace, c.runs.Item = true, true, "sto_2"
		w.TakesTurns(c.next, c.runs)
	}
}

func TestSessionsWithoutAPlaceRunOneAtATimeUnlessTheirAgentSaysHowMany(t *testing.T) {
	testutil.Beside(t)
	flow := func(name, does string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + does + "\npass = \"last\"\n[steps.last]\nend = true\n"
	}
	const light, does = "\nno_place = true", "\"\nskill = \"do\""
	files := map[string]string{factory.AgentsFile: readers, "skills/do.md": "Do it.\n",
		"workflows/quick.toml": flow("quick", "command = \"small\""+light), "workflows/one.toml": flow("one", "agent = \"coder"+does+light),
		"workflows/pair.toml": flow("pair", "agent = \"pair"+does+light), "workflows/heavy.toml": flow("heavy", "agent = \"pair"+does)}
	session := func(item, agent string) engine.Action {
		return engine.Action{Item: item, Step: "first", Kind: engine.KindAgent, Agent: agent, NoPlace: true}
	}
	command := engine.Action{Item: "next", Step: "first", Kind: engine.KindCommand, NoPlace: true}
	for _, at := range []string{"host 1", "host 2"} {
		w := hosttest.NewSmall(t)
		w.Put(files)
		for _, name := range []string{"next", "quick", "one", "pair", "heavy"} {
			hosttest.Must(t, w.Book.Create(name, engine.Created{Title: name, Repository: "child", Workflow: cmp.Or(map[string]string{"next": "small"}[name], name)}, hosttest.Ann))
		}
		w.Two(factory.Offer{Items: 9, Has: []string{factory.AgentOf("coder"), factory.AgentOf("other"), factory.AgentOf("pair")}})
		says := func(when string, a engine.Action, want string) {
			t.Helper()
			c := w.ReadConfig()
			for _, h := range w.Role.Known() {
				if h.Worker() != at {
					continue
				}
				if why, _ := w.Unfit(t.Context(), h, a, "child", w.Has(c)[at]); why != want {
					t.Errorf("%s, %s: %q and not %q", at, when, why, want)
				}
			}
		}
		other, review := session("next", "other"), session("next", "other")
		review.Kind, review.Gate = engine.KindCold, "read"
		w.Begin("quick", at)
		says("a session beside a command", other, "")
		says("a command beside a command", command, work.AlreadyQuick(command, "quick"))
		hosttest.Must(t, w.Book.Lapse("quick", at, "it stopped", factory.Satelle))
		w.Begin("one", at)
		says("a session beside a session", other, work.AlreadyQuick(other, "one"))
		says("a review beside a session", review, work.AlreadyQuick(review, "one"))
		says("a command beside a session", command, "")
		pair := session("next", "pair")
		says("the first of two", pair, "")
		w.Begin("pair", at)
		says("the second of two", pair, "")
		w.Begin("heavy", at)
		says("a third, with one of them at a place", pair, "agent pair has 2 of 2 sessions open")
	}

	w := hosttest.NewSmall(t)
	w.Put(files)
	runs := session("one", "coder")
	free := w.Occupy(runs)
	_, first := w.GetsPlace(t.Context(), command)
	_, second := w.GetsPlace(t.Context(), session("next", "pair"))
	if !first || !second {
		t.Error("under a lease a command or a session with a number of its own waits for another session")
	}
	w.WaitsUnderLease(session("next", "other"), free)
}

func TestAMachineShortOfMemoryBeginsNothingNewAndTheOthersTakeItsWork(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	const here, there = "it is short of memory: free memory is 6% and the least is 30%", "it is short of memory: free memory is 7% and the least is 10%"
	w := hosttest.NewSmall(t)
	m := &hosttest.Member{Trial: w}
	w.Put(map[string]string{factory.AgentsFile: readers, factory.MachinesFile: "max_stories = 9\n"})
	w.Able.Items = 9
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	works := hosttest.WorkOf("sto_1", "small")
	for what, a := range lightWork("sto_1") {
		works[what] = a
		a.NoPlace = true
		works[what+" without a place"] = a
	}
	all := func(when, want, because string) {
		t.Helper()
		for what, a := range works {
			w.GoesAs(when+" "+what, a, want, because)
		}
	}
	free := factory.Offer{Items: 1, Has: []string{factory.AgentOf("coder")}}
	pressed := free
	pressed.Load = hosttest.ShortOf("free memory is 7% and the least is 10%")
	now := time.Now()
	w.Left(9, now)
	w.Recall(now)
	m.Memory(now, 6, 0)
	w.Two(free)
	all("on a machine that works on nothing", "host 2", "")
	w.Begin("sto_2", "host 1")
	all("on a machine with an item", "host 2", "")
	w.Two(pressed)
	all("with both short", "", "m1: "+here+"; m2: "+there)

	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	if who, full := sh.Loop.Take(works["a step"]); who != "" || len(full) != 0 {
		t.Errorf("a refused story goes to %q and leaves %v to nothing behind it", who, full)
	}
	prime := works["a step"]
	prime.Prime = true
	w.GoesAs("a step for the prime", prime, "host 1", "")
	if open := w.Held()["host 1"]["sto_2"]; len(open) != 1 {
		t.Errorf("what ran there is now %+v", open)
	}
	for range 5 {
		now = now.Add(factory.Measuring)
		m.Memory(now, 50, 0)
	}
	all("a minute later", "host 1", "")
}

func TestStatusGivesTheShortageOfMemoryAtEachItemThatWaits(t *testing.T) {
	hosttest.OwnFolder(t)
	for name, config := range map[string]string{"with places": "", "at the pace": "[parallel]\nlimit = 1\n"} {
		t.Run(name, func(t *testing.T) {
			hosttest.Proc(t)
			want := "it is short of memory: free memory is 6% and the least is 30%"
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			if config != "" {
				w.Parallel("[machine]\n", "[machine]\n"+config)
				want = "the factory works on 1 of 1 items; " + want
			}
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
			}
			w.Begin("sto_1", factory.Worker)
			now := time.Now()
			w.Recall(now)
			(&hosttest.Member{Trial: w}).Memory(now, 6, 0)
			w.CheckPasses()
			hosttest.Must(t, w.NoteCheck())
			held, err := w.Lock()
			hosttest.Must(t, err)
			defer held.Close()
			s, err := w.Status(t.Context())
			hosttest.Must(t, err)
			for _, id := range []string{"sto_2", "sto_3"} {
				if !slices.ContainsFunc(s.Places, func(l factory.Line) bool {
					return l.Item == id && l.What == want
				}) {
					t.Errorf("%s waits for %+v and %+v", id, s.Places, s.Waits)
				}
			}
		})
	}

	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 1\n"})
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
	w.ReadyItems(2)
	w.Two(factory.Offer{Items: 1, Load: hosttest.ShortOf("it is so")})
	w.Begin("sto_1", "host 1")
	w.GoesAs("at the pace, beside another machine,", hosttest.WorkOf("sto_2", "small")["a step"], "", "the factory works on 1 of 1 items; m2: it is short of memory: it is so")
}

func TestWorkHandedToAMachineThatThenRanShortOfMemoryIsGivenBack(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	fl.Ready()
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.RaiseAt("sto_1")
	a.Until("the prime is full", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
	b.Until("the other machine knows its load", func() bool { return b.Loaded() != nil })
	short := &cloud.Shortage{Measure: factory.FreeMemory, Why: "free memory is 6% and the least is 10%", Since: time.Now()}
	var once sync.Once
	asked := func(*http.Request) {
		if a.Runs("sto_2") == "host 2" {
			once.Do(func() {
				if err := b.TurnsShort(short); err != nil {
					t.Error(err)
				}
			})
		}
	}
	a.Asked.Store(&asked)
	a.RaiseAt("sto_2")
	a.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "it is short of memory: "+short.Why)
	if lapsed := a.Did("sto_2", engine.OpLapsed); len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, short.Why) || factory.Exists(filepath.Join(fl.Folder, "sto_2")) {
		t.Errorf("the work that was handed over ended as %+v", lapsed)
	}
	hosttest.Must(t, b.TurnsShort(nil))
	a.Until("it is given to the same machine again", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) })
	if who := a.Runs("sto_2"); who != "host 2" {
		t.Errorf("it runs on %s", who)
	}
	fl.OpenItem("sto_1", "sto_2")

	w := hosttest.NewSmall(t)
	w.Stories(1)
	w.Parallel("", "")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{w.Root, "other"}, time.Now()))
	hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: []string{"one"}, Own: 1, Most: 1} }, time.Now()))
	_, err := p.Begins("other", "one", time.Now(), func() (bool, error) { return true, nil })
	hosttest.Must(t, err)
	w.LentBy(p)
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
	light := step
	light.NoPlace = true
	free := w.Occupy(engine.Action{Item: "sto_2", Step: "first", Kind: engine.KindCommand, NoPlace: true})
	defer free()
	for what, next := range map[string]engine.Action{"a step": step, "a step without a place": light} {
		hosttest.Must(t, (&hosttest.Member{Trial: w}).TurnsShort(nil))
		gave := make(chan string, 1)
		go func() {
			why, _ := w.GetsPlace(t.Context(), next)
			gave <- why
		}()
		select {
		case why := <-gave:
			t.Errorf("%s does not wait for its turn: %q", what, why)
			continue
		case <-time.After(factory.Every / 2):
		}
		hosttest.Must(t, (&hosttest.Member{Trial: w}).TurnsShort(short))
		if why := <-gave; why != "it is short of memory: "+short.Why {
			t.Errorf("%s that waits is given back with %q", what, why)
		}
	}
}

func TestTheLimitOfWorkWithoutAPlaceLeavesOutWhatComesBeforeAndAfterItsScript(t *testing.T) {
	testutil.OnTheRealClock(t, "it needs a real process: the script of a secret is held for longer than the limit")
	const longer = 11 * time.Second
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.HoldsUp("10s")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.AllKeepOne("a-value-of-one-4721")

	for workflow, gate := range map[string]string{"small": "", "judged": "slow"} {
		hosttest.Write(t, fl.File("shut"), "")
		ids := fl.OnBoth(workflow, gate)
		time.Sleep(longer)
		for _, id := range ids {
			if factory.Exists(fl.File("ran-" + id)) {
				t.Fatalf("the script of %s ran before it was let go", id)
			}
		}
		hosttest.Must(t, os.Remove(fl.File("shut")))
		fl.Pass(ids...)
	}

	hosttest.Write(t, fl.File("waits"), "")
	ids := fl.OnBoth("pushed", "")
	for _, id := range ids {
		a.Until("the commit of "+id+" is judged", func() bool { return factory.Exists(fl.File("ran-" + id)) })
	}
	time.Sleep(longer)
	hosttest.Must(t, os.Remove(fl.File("waits")))
	fl.Pass(ids...)

	hosttest.Must(t, os.Remove(a.VaultOne()))
	a.Able.Forget(factory.SecretOf("ONE"))
	a.Until("the prime has no secret", func() bool { return a.Able.Misses(factory.SecretOf("ONE")) })
	fl.ReportsLate("sto_late", b, func() { time.Sleep(longer) })
	fl.Pass("sto_late")
}

func TestAScriptWithoutAPlaceEndsAtItsLimitCountedFromItsStart(t *testing.T) {
	testutil.Beside(t)
	const limit = 5 * time.Second
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.HoldsUp("5s")
	a := fl.Hosts[0]
	fl.Ready()
	fl.AllKeepOne("a-value-of-one-4722")
	hosttest.Write(t, fl.File("hangs"), "")
	for _, c := range []struct{ workflow, gate, why string }{
		{"small", "", "it was tried twice: first the limit of 5s for work without a place ran out; then the limit of 5s for work without a place ran out"},
		{"judged", "slow", "slow cannot: it was tried twice: first the limit of 5s ran out; then the limit of 5s ran out"},
	} {
		hosttest.Write(t, fl.File("shut"), "")
		ids := fl.OnBoth(c.workflow, c.gate)
		time.Sleep(limit + time.Second)
		opened := time.Now()
		hosttest.Must(t, os.Remove(fl.File("shut")))
		for _, id := range ids {
			a.Until(id+" leaves its step", func() bool { return a.ItemNow(id).Step != "first" })
			if it := a.ItemNow(id); it.Step != "held" || it.Last.Reason != c.why {
				t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
			}
			pids := strings.Fields(hosttest.Read(t, fl.Folder, "ran-"+id))
			if len(pids) != 2 {
				t.Errorf("the script of %s ran as %q", id, pids)
			}
			for _, said := range pids {
				pid, err := strconv.Atoi(said)
				hosttest.Must(t, err)
				if !hosttest.Dead(pid) {
					t.Errorf("the script of %s still runs as %d", id, pid)
				}
			}
			var who []string
			for _, begun := range a.Did(id, engine.OpStarted) {
				if begun.NoPlace {
					who = append(who, begun.Worker)
				}
			}
			if len(who) != 2 || who[0] != who[1] {
				t.Errorf("%s was tried on %q", id, who)
			}
			for _, e := range a.Events0() {
				if e.Subject != id || e.Operation != engine.OpFinished || !strings.Contains(e.Evidence, "ran out") {
					continue
				}
				at, err := time.Parse(time.RFC3339Nano, e.At)
				hosttest.Must(t, err)
				if at.Before(opened.Add(limit)) {
					t.Errorf("the script of %s could start at %s and was ended at %s", id, opened, at)
				}
			}
		}
	}
	if factory.Exists(fl.File("together")) {
		t.Errorf("a second try began before the first had ended: %s", hosttest.Read(t, fl.Folder, "together"))
	}
}

func TestWorkOnAnotherMachineEndsWhenItsScriptDoesNotStartOrItsResultDoesNotCome(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Around = 20 * time.Second
	fl := s.HoldsUp("1m")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	b.Keeps("a-value-of-one-4723")
	stuck := func(id, why string) {
		t.Helper()
		a.Until(id+" is stuck", func() bool { return a.ItemNow(id).Step == "held" })
		if it := a.ItemNow(id); it.Last.Reason != why {
			t.Errorf("%s is stuck: %s", id, it.Last.Reason)
		}
	}
	hosttest.Write(t, fl.File("shut"), "")
	a.RaiseAs("sto_first", "child", "small")
	stuck("sto_first", "it was tried twice: first its script did not start within 20s; then its script did not start within 20s")
	hosttest.Must(t, os.Remove(fl.File("shut")))
	if factory.Exists(fl.File("ran-sto_first")) {
		t.Error("the script ran")
	}
	fl.ReportsLate("sto_late", b, func() {
		a.Until("the prime hears that the script has ended", func() bool {
			b.Share.Hurry.Store(true)
			a.Share.Hurry.Store(true)
			return slices.Contains(a.ScriptsOf("host 2"), factory.ScriptAt{Event: fl.LastStart("sto_late"), Ended: true})
		})
		stuck("sto_late", "slow cannot: it was tried twice: first its script ended, and its result did not come within 20s; then its script did not start within 20s")
	})
	for _, id := range []string{"sto_first", "sto_late"} {
		for _, begun := range a.Did(id, engine.OpStarted) {
			if begun.NoPlace && begun.Worker != "host 2" {
				t.Errorf("%s ran on %s", id, begun.Worker)
			}
		}
	}
}

func TestTheSecondTryStartsFromTheSameRevisionWhateverTheFirstLeft(t *testing.T) {
	testutil.Beside(t)
	const light = "no_place = true\nlimit = \"4s\"\nsecrets = [\"ONE\"]\n"
	const starts = "echo \"$(git rev-parse HEAD) $(git status --porcelain | wc -l) $(ls half loose 2>/dev/null | wc -l)\" >> $stage/began-$SATELLE_ITEM\n" +
		"if [ $(wc -l < $stage/began-$SATELLE_ITEM) = 1 ]; then\n\techo half > half\n\tgit add half\n\tgit commit --quiet -m half\n\tgit rev-parse HEAD > $stage/half-$SATELLE_ITEM\n\techo loose > loose\n\tsleep 300\nfi\n"
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n"
	}
	for at, where := range []string{"the prime", "another machine"} {
		t.Run("on "+where, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := s.Fleet(2, hosttest.TheSecret, map[string]string{
				"small.toml":  flow("small", "command = \"make\"\n"+light),
				"pushed.toml": flow("pushed", "command = \"make\"\nbefore_push = [\"clean\"]\n"+light),
				"judged.toml": flow("judged", "command = \"small\"\ngates = [\"messy\"]\n"),
				"rules.toml":  "[gates.messy]\ncommand = \"messy\"\n" + light + "[gates.clean]\ncommand = \"clean\"\n" + hosttest.OnlyRule,
			}, map[string]string{
				"one": hosttest.ReadsOne, "messy": starts, "make": starts + "echo whole > whole\ngit add whole\ngit commit --quiet -m whole\n",
				"clean": "git rev-parse HEAD >> $stage/judged-$SATELLE_ITEM\n",
			})
			a, on := fl.Hosts[0], fl.Hosts[at]
			fl.Ready()
			on.Keeps("a-value-of-one-4724")
			for _, c := range []struct{ workflow, gate string }{{"small", ""}, {"pushed", ""}, {"judged", "messy"}} {
				if c.gate != "" && on == a {
					continue
				}
				id := "sto_" + c.workflow
				a.RaiseAs(id, "child", c.workflow)
				a.Until(id+" leaves its step", func() bool { return a.ItemNow(id).Step != "first" })
				it, half := a.ItemNow(id), strings.TrimSpace(hosttest.Read(t, fl.Folder, "half-"+id))
				if it.Step != "last" {
					t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
				}
				began := strings.Split(strings.TrimSpace(hosttest.Read(t, fl.Folder, "began-"+id)), "\n")
				if len(began) != 2 || began[0] != began[1] || !strings.HasSuffix(began[1], " 0 0") {
					t.Errorf("the tries of %s began at %q", id, began)
				}
				ends := a.EndsOf(id, c.gate)
				if len(ends) != 2 || !ends[0].Again || !ends[0].Overran || ends[0].After != nil || len(ends[0].BeforePush) != 0 || ends[1].Verdict != engine.Passed {
					t.Errorf("the tries of %s ended with %+v", id, ends)
				}
				for _, begun := range a.Did(id, engine.OpStarted) {
					if begun.NoPlace && begun.Worker != on.Me() {
						t.Errorf("%s ran on %s", id, begun.Worker)
					}
				}
				for _, e := range a.Events0() {
					if strings.Contains(e.Evidence, half) {
						t.Errorf("the ledger names what the first try of %s committed: %s", id, e.Evidence)
					}
				}
				if hosttest.Has(t, fl.Bare, half) {
					t.Errorf("what the first try of %s committed is at the remote", id)
				}
				if c.gate == "" && (!hosttest.Has(t, fl.Bare, it.Revision.ID) || hosttest.Git(t, fl.Bare, "ls-tree", "--name-only", it.Revision.ID, "half", "whole") != "whole") {
					t.Errorf("the remote does not hold the work of the second try of %s at %s", id, it.Revision.ID)
				}
				if c.workflow == "pushed" && strings.TrimSpace(hosttest.Read(t, fl.Folder, "judged-"+id)) != it.Revision.ID {
					t.Errorf("the gate before the push judged %q and not %s alone", hosttest.Read(t, fl.Folder, "judged-"+id), it.Revision.ID)
				}
			}
		})
	}

	w := hosttest.NewStepped(t, flow("small", "command = \"small\"\ngates = [[\"messy\", \"beside\"]]\n"), "workflows/rules.toml",
		"[gates.messy]\ncommand = \"small\"\nno_place = true\n[gates.beside]\ncommand = \"small\"\n"+hosttest.OnlyRule)
	p := w.Story("sto_1", "child")
	old := w.Recorded("sto_1").ID
	w.Works(t.Context(), "sto_1", verdictOf(engine.Passed))
	ends := func(a engine.Action, r engine.Report) {
		t.Helper()
		if r.Now != nil && r.Now.ID != old {
			t.Errorf("gate %s ends at %s and not at %s", a.Gate, r.Now.ID, old)
		}
		hosttest.Must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Gate: a.Gate, Attempt: a.Attempt, Revision: old, Report: r}, factory.Satelle))
	}
	messy := func() engine.Report {
		w.Commit(p, "half")
		hosttest.Write(t, filepath.Join(p.Dir, "loose"), "loose\n")
		return engine.Report{Verdict: engine.Cannot, Reason: "slow", Overran: true}
	}
	beside, first := w.BeginGate("sto_1", "beside", w.Me()), w.BeginGate("sto_1", "messy", w.Me())
	stands := func(context.Context, engine.Action) (engine.Report, error) {
		found, _ := w.Turns.LoadOrStore("sto_1", &work.Turn{})
		done, err := found.(*work.Turn).Command(func() error { return nil })
		hosttest.Must(t, err)
		defer done()
		hosttest.Write(t, filepath.Join(p.Dir, "mine"), "mine\n")
		ends(first, w.Runner(func(context.Context, engine.Action) (engine.Report, error) { return messy(), nil }).Run(t.Context(), first))
		if !factory.Exists(filepath.Join(p.Dir, "mine")) || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != old {
			t.Error("the files of a gate that runs beside it are gone, or the branch is not back")
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}
	ends(beside, w.Runner(stands).Run(t.Context(), beside))
	if r := w.ItemNow("sto_1").Results["beside#0"]; r.Verdict != engine.Passed || r.Revision.ID != old {
		t.Errorf("the gate beside it has the result %+v", r)
	}

	w.Commit(p, "later")
	second := w.BeginGate("sto_1", "messy", w.Me())
	lock := filepath.Join(w.Child, ".git", "refs", "heads", "satelle", "sto_1.lock")
	hosttest.Write(t, lock, "")
	ran := false
	runs := func(context.Context, engine.Action) (engine.Report, error) {
		ran = true
		return messy(), nil
	}
	if r := w.Runner(runs).Run(t.Context(), second); ran || r.Lost == "" {
		t.Errorf("with a worktree that cannot be put back the script ran: %t, %+v", ran, r)
	}
	hosttest.Must(t, os.Remove(lock))
	hosttest.Must(t, w.Book.Lapse("sto_1", w.Me(), "given back", factory.Satelle))
	second = w.BeginGate("sto_1", "messy", w.Me())
	r := w.Runner(runs).Run(t.Context(), second)
	if second.Second == nil || !ran || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != old || factory.Exists(filepath.Join(p.Dir, "half")) || factory.Exists(filepath.Join(p.Dir, "loose")) {
		t.Errorf("after the second try ran out the worktree is at %s and holds what it left", hosttest.Git(t, p.Dir, "rev-parse", "HEAD"))
	}
	ends(second, r)
	if it := w.ItemNow("sto_1"); it.Revision.ID != old || it.Results["messy#0"].Reason != "it was tried twice: first slow; then slow" {
		t.Errorf("the item is at %s with %+v", it.Revision.ID, it.Results["messy#0"])
	}
}

func TestAGateThatCommitsAndRunsOutTwiceEndsOnTheRevisionItWasAskedFor(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"messy\"]\npass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n",
		"workflows/rules.toml", "[gates.messy]\ncommand = \"messy\"\nno_place = true\nlimit = \"2s\"\n"+hosttest.OnlyRule,
		"scripts/messy", "#!/bin/sh\ngit log --format=%s >> ../asked\necho $$ > half\ngit add half\ngit commit --quiet -m half\nsleep 300\n")
	p := w.Story("sto_1", "child")
	old := w.Recorded("sto_1")
	w.Works(t.Context(), "sto_1", verdictOf(engine.Passed))
	for range 2 {
		w.BeginGate("sto_1", "messy", w.Me())
		a := w.Book.Begun(func(engine.Action) bool { return true })[0]
		r := w.Runner(w.RunCommand).Run(t.Context(), a)
		now, err := w.After(t.Context(), a, r)
		hosttest.Must(t, err)
		if at := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); now.ID != old.ID || at != old.ID {
			t.Errorf("after the gate the item is at %s and its branch at %s, and not at %s", now.ID, at, old.ID)
		}
		hosttest.Must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Gate: a.Gate, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, factory.Satelle))
	}
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	if len(due) != 1 || due[0].To != "held" || due[0].Reason != "messy cannot: it was tried twice: first the limit of 2s ran out; then the limit of 2s ran out" {
		t.Errorf("after both this is due: %+v", due)
	}
	if asked := hosttest.Read(t, filepath.Dir(p.Dir), "asked"); strings.Contains(asked, "half") {
		t.Errorf("the second try began with what the first had committed: %q", asked)
	}
}
