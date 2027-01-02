package host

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
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const noPlace = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nno_place = true\npass = \"last\"\n[steps.last]\nend = true\n"

const readers = coder + "[agents.other]\nprogram = \"claude\"\nmodel = \"coder\"\nfamily = \"one\"\nlimit = \"5m\"\n" +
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
	t.Parallel()
	virtually(t, func(t *testing.T) {
		runsAs(t, "light-reader", "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{
			"small.toml":      "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"quick.toml":      "name = \"quick\"\nstart = \"look\"\n[steps.look]\nagent = \"reader\"\nskill = \"do\"\nno_place = true\npass = \"apply\"\n[steps.apply]\ncommand = \"apply\"\nprime = true\nno_place = true\ngates = [[\"light\", \"glance\"]]\npass = \"long\"\n[steps.long]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"rules.toml":      "[[workflows.rule]]\ncategory = \"quick\"\nworkflow = \"quick\"\n[gates.light]\ncommand = \"light\"\nno_place = true\n[gates.glance]\nreview = \"do\"\nagents = [\"reader\"]\nno_place = true\n" + onlyRule,
			"../skills/do.md": "Do it.\n", "../agents.toml": "[agents.reader]\nprogram = \"claude\"\nmodel = \"light-reader\"\nfamily = \"one\"\nlimit = \"1m\"\n",
		}, map[string]string{"hold": hold, "apply": "echo $SATELLE_ITEM >> $stage/applied\n", "light": "true\n"})
		fl.bothWork()
		a := fl.hosts[0]
		a.raise("sto_3")
		a.lists("sto_3", func(s Status) []Line { return s.Places }, "m1: this machine works on 1 of 1 items")
		must(t, a.Book.Create("sto_4", engine.Created{Title: "quick", Repository: "child", Category: "quick"}, ann))
		a.until("the step is done", func() bool { return exists(filepath.Join(fl.stage, "applied")) })
		a.lists("sto_4", func(s Status) []Line { return s.Places }, "m1: this machine works on 1 of 1 items", "m2: it works on 1 of 1 items")
		if one, two := a.runs("sto_1"), a.runs("sto_2"); one != "host 1" || two != "host 2" {
			t.Errorf("the long stories run on %q and %q", one, two)
		}
		var begun []string
		for _, b := range a.did("sto_4", engine.OpStarted) {
			if begun = append(begun, b.Step+" "+b.Gate); b.Step == "apply" && b.Gate == "" && b.Worker != "host 1" {
				t.Errorf("the step for the prime runs on %s", b.Worker)
			}
		}
		slices.Sort(begun)
		if want := []string{"apply ", "apply glance", "apply light", "look "}; !slices.Equal(begun, want) {
			t.Errorf("begun is %q and not %q", begun, want)
		}
		fl.open("sto_1")
		a.until("the next step has the place", func() bool { return exists(filepath.Join(fl.stage, "sto_4")) })
		fl.open("sto_2", "sto_3", "sto_4")
	})
}

func TestAGatePutsItsQuestionOnAMachineThatIsFull(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		flow := func(name, first string) string {
			return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "[steps.last]\nend = true\n"
		}
		fl := s.fleet(1, "[parallel]\nlimit = 1\n", map[string]string{
			"small.toml":  flow("small", "command = \"hold\"\npass = \"last\"\n"),
			"needs.toml":  flow("needs", "needs = [\"asked\"]\ncommand = \"hold\"\npass = \"last\"\n"),
			"gates.toml":  flow("gates", "gates = [\"asked\"]\npass = \"last\"\n"),
			"routed.toml": flow("routed", "[[route]]\nfrom = [\"first\"]\nto = \"last\"\ngates = [\"asked\"]\n"),
			"rules.toml":  "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\napart = true\nlimit = \"1h\"\n" + onlyRule,
		}, map[string]string{"hold": hold,
			"send":  "echo start >> $stage/asked-$SATELLE_ITEM\n" + awaits("$stage/sent-$SATELLE_ITEM"),
			"reply": "[ -e $stage/answer ] || exit 75\n"})
		fl.ready()
		a := fl.hosts[0]
		full := func(id string) {
			t.Helper()
			a.lists(id, func(s Status) []Line { return s.Places }, "works on 1 of 1 items")
		}
		a.raise("sto_1")
		a.until("the first story works", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
		a.raise("sto_2")
		full("sto_2")
		for i, name := range []string{"needs", "gates", "routed"} {
			must(t, a.Book.Create(name, engine.Created{Title: name, Repository: "child", Workflow: name}, ann))
			if name == "routed" {
				must(t, a.Book.Move(name, "last", "", "", ann))
			}
			a.until(name+" is asked", func() bool { return exists(filepath.Join(fl.stage, "asked-"+name)) })
			full("sto_2")
			if i == 0 {
				must(t, a.Book.Create("next", engine.Created{Title: "next", Repository: "child", Workflow: "gates"}, ann))
				a.waits("next", alreadyQuick(engine.Action{}, name))
				write(t, filepath.Join(fl.stage, "sent-next"), "")
			}
			if a.ended("sto_1") || a.runs("sto_1") != "host 1" {
				t.Errorf("the first story does not work while %s is asked", name)
			}
			write(t, filepath.Join(fl.stage, "sent-"+name), "")
		}
		write(t, filepath.Join(fl.stage, "answer"), "")
		for _, name := range []string{"next", "gates", "routed"} {
			a.until(name+" ends", func() bool { return a.ended(name) })
		}
		full("needs")
		fl.open("sto_1", "sto_2", "needs")
	})
}

func TestNothingThatFillsAMachineHoldsBackAStepThatNeedsNoPlace(t *testing.T) {
	ownFolder(t)
	works := func(w *trial) { w.count("sto_2", 1); w.count("sto_3", 1) }
	for _, c := range []struct {
		name, config string
		other        offer
		prime        bool
		fills        func(*trial)
		why, who     string
	}{
		{"the number of items", "", offer{Items: 9}, true, works, "this machine works on 2 of 2 items", "host 1"},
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
		w.put(map[string]string{agentsFile: readers})
		if c.config != "" {
			w.parallel("[machine]\n", "[machine]\n"+c.config)
		}
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		c.other.Has = []string{agentOf("coder")}
		w.two(c.other)
		c.fills(w)
		program, err := os.Executable()
		must(t, err)
		sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
		must(t, err)
		for what, a := range lightWork("sto_1") {
			a.Prime = c.prime
			if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.Contains(why, c.why) {
				t.Errorf("%s: %s that needs a place goes to %q: %s", c.name, what, who, why)
			}
			a.NoPlace = true
			if who, why, full := w.assign(t.Context(), a); who != c.who || len(full) != 0 {
				t.Errorf("%s: %s that needs none goes to %q and not to %s, and %v are full: %s", c.name, what, who, c.who, full, why)
			}
			if began, err := sh.loop.Starts(a, c.who, func() (bool, error) { return true, nil }); !began || err != nil {
				t.Errorf("%s: %s that needs no place is given out and not begun: %v", c.name, what, err)
			}
		}
	}

	w := newSmall(t)
	w.put(map[string]string{agentsFile: readers, "workflows/rules.toml": "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n" + onlyRule})
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	w.two(offer{Items: 9, Has: []string{agentOf("coder")}})
	w.begin("sto_2", "host 1")
	for what, a := range lightWork("sto_1") {
		a.Prime, a.NoPlace = true, true
		if who, why, _ := w.assign(t.Context(), a); who != "" || !strings.Contains(why, "group heavy has 1 of 1 items on this machine") {
			t.Errorf("past a full group %s goes to %q: %s", what, who, why)
		}
	}
}

func TestAMachineRunsOneStepWithoutAPlaceAtATime(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{"small.toml": strings.Replace(noPlace, "command = \"small\"", "command = \"hold\"\nlimit = \"1h\"", 1), "rules.toml": onlyRule}, map[string]string{"hold": hold})
		fl.bothWork()
		a := fl.hosts[0]
		a.raise("sto_3")
		a.waits("sto_3", "m1: "+alreadyQuick(engine.Action{}, "sto_1"), "m2: "+alreadyQuick(engine.Action{}, "sto_2"))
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
		step, gate := lightWork("sto_1")["the command of a step"], lightWork("sto_1")["the command of a gate"]
		for _, c := range []struct{ next, runs engine.Action }{{step, step}, {gate, step}, {step, gate}} {
			c.next.NoPlace, c.runs.NoPlace, c.runs.Item = true, true, "sto_2"
			w.takesTurns(c.next, c.runs)
		}
	})
}

func (w *trial) takesTurns(next, runs engine.Action) {
	w.t.Helper()
	free := w.occupy(runs)
	if who, why, _ := w.assign(w.t.Context(), next); who != "" || why != alreadyQuick(next, runs.Item) {
		w.t.Errorf("beside one that no longer counts and still runs it goes to %q: %s", who, why)
	}
	w.waitsUnderLease(next, free)
	if who, why, _ := w.assign(w.t.Context(), next); who == "" {
		w.t.Errorf("after the other has ended it goes nowhere: %s", why)
	}
}

func (w *trial) waitsUnderLease(next engine.Action, free func()) {
	w.t.Helper()
	got, began := make(chan struct{}), false
	go func() {
		defer close(got)
		_, began = w.getsPlace(w.t.Context(), next)
	}()
	select {
	case <-got:
		w.t.Error("under a lease it begins although it has to wait")
	case <-time.After(every / 2):
	}
	free()
	if <-got; !began {
		w.t.Error("under a lease it does not begin when nothing holds it back")
	}
}

func TestSessionsWithoutAPlaceRunOneAtATimeUnlessTheirAgentSaysHowMany(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		flow := func(name, does string) string {
			return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + does + "\npass = \"last\"\n[steps.last]\nend = true\n"
		}
		const light, does = "\nno_place = true", "\"\nskill = \"do\""
		files := map[string]string{agentsFile: readers, "skills/do.md": "Do it.\n",
			"workflows/quick.toml": flow("quick", "command = \"small\""+light), "workflows/one.toml": flow("one", "agent = \"coder"+does+light),
			"workflows/pair.toml": flow("pair", "agent = \"pair"+does+light), "workflows/heavy.toml": flow("heavy", "agent = \"pair"+does)}
		session := func(item, agent string) engine.Action {
			return engine.Action{Item: item, Step: "first", Kind: engine.KindAgent, Agent: agent, NoPlace: true}
		}
		command := engine.Action{Item: "next", Step: "first", Kind: engine.KindCommand, NoPlace: true}
		for _, at := range []string{"host 1", "host 2"} {
			w := newSmall(t)
			w.put(files)
			for _, name := range []string{"next", "quick", "one", "pair", "heavy"} {
				must(t, w.Book.Create(name, engine.Created{Title: name, Repository: "child", Workflow: cmp.Or(map[string]string{"next": "small"}[name], name)}, ann))
			}
			w.two(offer{Items: 9, Has: []string{agentOf("coder"), agentOf("other"), agentOf("pair")}})
			says := func(when string, a engine.Action, want string) {
				t.Helper()
				c := w.settings()
				for _, h := range w.role.known() {
					if h.Worker() != at {
						continue
					}
					if why, _ := w.unfit(t.Context(), h, a, "child", w.has(c)[at]); why != want {
						t.Errorf("%s, %s: %q and not %q", at, when, why, want)
					}
				}
			}
			other, review := session("next", "other"), session("next", "other")
			review.Kind, review.Gate = engine.KindCold, "read"
			w.begin("quick", at)
			says("a session beside a command", other, "")
			says("a command beside a command", command, alreadyQuick(command, "quick"))
			must(t, w.Book.Lapse("quick", at, "it stopped", satelle))
			w.begin("one", at)
			says("a session beside a session", other, alreadyQuick(other, "one"))
			says("a review beside a session", review, alreadyQuick(review, "one"))
			says("a command beside a session", command, "")
			pair := session("next", "pair")
			says("the first of two", pair, "")
			w.begin("pair", at)
			says("the second of two", pair, "")
			w.begin("heavy", at)
			says("a third, with one of them at a place", pair, "agent pair has 2 of 2 sessions open")
		}

		w := newSmall(t)
		w.put(files)
		runs := session("one", "coder")
		free := w.occupy(runs)
		_, first := w.getsPlace(t.Context(), command)
		_, second := w.getsPlace(t.Context(), session("next", "pair"))
		if !first || !second {
			t.Error("under a lease a command or a session with a number of its own waits for another session")
		}
		w.waitsUnderLease(session("next", "other"), free)
	})
}

func shortOf(why string) *cloud.Load {
	return &cloud.Load{Number: 9, Most: 9, Short: &cloud.Shortage{Measure: freeMemory, Why: why, Since: time.Now()}}
}

func (m *member) turnsShort(l *cloud.Shortage) error {
	g := &m.gauge
	g.mu.Lock()
	defer g.mu.Unlock()
	now := cloud.Load{Number: 1, Most: 1}
	if g.last != nil {
		now = *g.last
	}
	g.short, g.eased, now.Short = l, time.Time{}, l
	m.share.hurry.Store(true)
	return m.keepLoad(now)
}

func TestAMachineShortOfMemoryBeginsNothingNewAndTheOthersTakeItsWork(t *testing.T) {
	ownFolder(t)
	proc(t)
	const here, there = "it is short of memory: free memory is 6% and the least is 30%", "it is short of memory: free memory is 7% and the least is 10%"
	w := newSmall(t)
	m := &member{trial: w}
	w.put(map[string]string{agentsFile: readers, machinesFile: "max_stories = 9\n"})
	w.able.items = 9
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	works := workOf("sto_1", "small")
	for what, a := range lightWork("sto_1") {
		works[what] = a
		a.NoPlace = true
		works[what+" without a place"] = a
	}
	all := func(when, want, because string) {
		t.Helper()
		for what, a := range works {
			w.goes(when+" "+what, a, want, because)
		}
	}
	free := offer{Items: 1, Has: []string{agentOf("coder")}}
	pressed := free
	pressed.Load = shortOf("free memory is 7% and the least is 10%")
	now := time.Now()
	w.left(9, now)
	w.recall(now)
	m.memory(now, 6, 0)
	w.two(free)
	all("on a machine that works on nothing", "host 2", "")
	w.begin("sto_2", "host 1")
	all("on a machine with an item", "host 2", "")
	w.two(pressed)
	all("with both short", "", "m1: "+here+"; m2: "+there)

	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	if who, full := sh.loop.Take(works["a step"]); who != "" || len(full) != 0 {
		t.Errorf("a refused story goes to %q and leaves %v to nothing behind it", who, full)
	}
	prime := works["a step"]
	prime.Prime = true
	w.goes("a step for the prime", prime, "host 1", "")
	if open := w.held()["host 1"]["sto_2"]; len(open) != 1 {
		t.Errorf("what ran there is now %+v", open)
	}
	for range 5 {
		now = now.Add(measuring)
		m.memory(now, 50, 0)
	}
	all("a minute later", "host 1", "")
}

func TestStatusGivesTheShortageOfMemoryAtEachItemThatWaits(t *testing.T) {
	ownFolder(t)
	for name, config := range map[string]string{"with places": "", "at the pace": "[parallel]\nlimit = 1\n"} {
		t.Run(name, func(t *testing.T) {
			proc(t)
			want := "it is short of memory: free memory is 6% and the least is 30%"
			w := newSmall(t)
			w.apply()
			if config != "" {
				w.parallel("[machine]\n", "[machine]\n"+config)
				want = "the factory works on 1 of 1 items; " + want
			}
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
			}
			w.begin("sto_1", worker)
			now := time.Now()
			w.recall(now)
			(&member{trial: w}).memory(now, 6, 0)
			w.checkPasses()
			must(t, w.noteCheck())
			held, err := w.lock()
			must(t, err)
			defer held.Close()
			s, err := w.Status(t.Context())
			must(t, err)
			for _, id := range []string{"sto_2", "sto_3"} {
				if !slices.ContainsFunc(s.Places, func(l Line) bool {
					return l.Item == id && l.What == want
				}) {
					t.Errorf("%s waits for %+v and %+v", id, s.Places, s.Waits)
				}
			}
		})
	}

	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 1\n"})
	w.parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
	w.readyItems(2)
	w.two(offer{Items: 1, Load: shortOf("it is so")})
	w.begin("sto_1", "host 1")
	w.goes("at the pace, beside another machine,", workOf("sto_2", "small")["a step"], "", "the factory works on 1 of 1 items; m2: it is short of memory: it is so")
}

func TestWorkHandedToAMachineThatThenRanShortOfMemoryIsGivenBack(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
		fl.ready()
		a, b := fl.hosts[0], fl.hosts[1]
		a.raise("sto_1")
		a.until("the prime is full", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
		b.until("the other machine knows its load", func() bool { return b.loaded() != nil })
		short := &cloud.Shortage{Measure: freeMemory, Why: "free memory is 6% and the least is 10%", Since: time.Now()}
		var once sync.Once
		asked := func(*http.Request) {
			if a.runs("sto_2") == "host 2" {
				once.Do(func() {
					if err := b.turnsShort(short); err != nil {
						t.Error(err)
					}
				})
			}
		}
		a.asked.Store(&asked)
		a.raise("sto_2")
		a.lists("sto_2", func(s Status) []Line { return s.Places }, "it is short of memory: "+short.Why)
		if lapsed := a.did("sto_2", engine.OpLapsed); len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, short.Why) || exists(filepath.Join(fl.stage, "sto_2")) {
			t.Errorf("the work that was handed over ended as %+v", lapsed)
		}
		must(t, b.turnsShort(nil))
		a.until("it is given to the same machine again", func() bool { return exists(filepath.Join(fl.stage, "sto_2")) })
		if who := a.runs("sto_2"); who != "host 2" {
			t.Errorf("it runs on %s", who)
		}
		fl.open("sto_1", "sto_2")

		w := newSmall(t)
		w.stories(1)
		w.parallel("", "")
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		p := &places{}
		must(t, p.joins([]string{w.Root, "other"}, time.Now()))
		must(t, p.says("other", func() atHand { return atHand{busy: []string{"one"}, own: 1, most: 1} }, time.Now()))
		_, err := p.begins("other", "one", time.Now(), func() (bool, error) { return true, nil })
		must(t, err)
		w.lentBy(p)
		step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand}
		light := step
		light.NoPlace = true
		free := w.occupy(engine.Action{Item: "sto_2", Step: "first", Kind: engine.KindCommand, NoPlace: true})
		defer free()
		for what, next := range map[string]engine.Action{"a step": step, "a step without a place": light} {
			must(t, (&member{trial: w}).turnsShort(nil))
			gave := make(chan string, 1)
			go func() {
				why, _ := w.getsPlace(t.Context(), next)
				gave <- why
			}()
			select {
			case why := <-gave:
				t.Errorf("%s does not wait for its turn: %q", what, why)
				continue
			case <-time.After(every / 2):
			}
			must(t, (&member{trial: w}).turnsShort(short))
			if why := <-gave; why != "it is short of memory: "+short.Why {
				t.Errorf("%s that waits is given back with %q", what, why)
			}
		}
	})
}

const theSecret = "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n"

func (s *site) holdsUp(limit string) *fleet {
	s.t.Helper()
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n"
	}
	light := "no_place = true\nlimit = \"" + limit + "\"\n"
	return s.fleet(2, theSecret, map[string]string{
		"small.toml":  flow("small", "command = \"slow\"\nsecrets = [\"ONE\"]\n"+light),
		"judged.toml": flow("judged", "command = \"small\"\ngates = [\"slow\"]\n"),
		"pushed.toml": flow("pushed", "command = \"make\"\nbefore_push = [\"clean\"]\n"+light),
		"rules.toml":  "[gates.slow]\ncommand = \"slow\"\nsecrets = [\"ONE\"]\n" + light + "[gates.clean]\ncommand = \"clean\"\n" + onlyRule,
	}, map[string]string{
		"one":   "while [ -e $stage/shut ]; do sleep 0.1; done\n" + readsOne,
		"slow":  "[ ! -s $stage/ran-$SATELLE_ITEM ] || ! kill -0 $(cat $stage/ran-$SATELLE_ITEM) 2>/dev/null || echo $SATELLE_ITEM >> $stage/together\necho $$ >> $stage/ran-$SATELLE_ITEM\n[ ! -e $stage/hangs ] || {\n" + hangs + "}\n" + awaitsGone("$stage/waits"),
		"make":  "echo made > made\ngit add made\ngit commit --quiet -m made\n",
		"clean": "echo judged > $stage/ran-$SATELLE_ITEM\n" + awaitsGone("$stage/waits"),
	})
}

func (fl *fleet) file(name string) string { return filepath.Join(fl.stage, name) }

func (fl *fleet) onBoth(workflow, gate string) (ids []string) {
	fl.t.Helper()
	a := fl.hosts[0]
	var who []string
	for _, id := range []string{"sto_" + workflow + "1", "sto_" + workflow + "2"} {
		a.raiseAs(id, "child", workflow)
		a.until(id+" is begun", func() bool {
			begun := a.Book.Begun(func(o engine.Action) bool { return o.Item == id && o.Gate == gate })
			if len(begun) != 0 {
				who = append(who, begun[0].Worker)
			}
			return len(begun) != 0
		})
		ids = append(ids, id)
	}
	if slices.Sort(who); !slices.Equal(who, []string{"host 1", "host 2"}) {
		fl.t.Fatalf("%s runs on %q", workflow, who)
	}
	return ids
}

func (fl *fleet) pass(ids ...string) {
	fl.t.Helper()
	a := fl.hosts[0]
	for _, id := range ids {
		a.until(id+" leaves its step", func() bool { return a.itemNow(id).Step != "first" })
		if it := a.itemNow(id); it.Step != "last" {
			fl.t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
		}
	}
}

func TestTheLimitOfWorkWithoutAPlaceLeavesOutWhatComesBeforeAndAfterItsScript(t *testing.T) {
	testutil.OnTheRealClock(t, "it needs a real process: the script of a secret is held for longer than the limit")
	const longer = 11 * time.Second
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.holdsUp("10s")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.allKeepOne("a-value-of-one-4721")

	for workflow, gate := range map[string]string{"small": "", "judged": "slow"} {
		write(t, fl.file("shut"), "")
		ids := fl.onBoth(workflow, gate)
		time.Sleep(longer)
		for _, id := range ids {
			if exists(fl.file("ran-" + id)) {
				t.Fatalf("the script of %s ran before it was let go", id)
			}
		}
		must(t, os.Remove(fl.file("shut")))
		fl.pass(ids...)
	}

	write(t, fl.file("waits"), "")
	ids := fl.onBoth("pushed", "")
	for _, id := range ids {
		a.until("the commit of "+id+" is judged", func() bool { return exists(fl.file("ran-" + id)) })
	}
	time.Sleep(longer)
	must(t, os.Remove(fl.file("waits")))
	fl.pass(ids...)

	must(t, os.Remove(a.vaultOne()))
	a.able.forget(secretOf("ONE"))
	a.until("the prime has no secret", func() bool { return a.able.misses(secretOf("ONE")) })
	fl.reportsLate("sto_late", b, func() { time.Sleep(longer) })
	fl.pass("sto_late")
}

func (fl *fleet) reportsLate(id string, on *member, meanwhile func()) {
	fl.t.Helper()
	write(fl.t, fl.file("waits"), "")
	fl.hosts[0].raiseAs(id, "child", "judged")
	on.until("the gate of "+id+" runs", func() bool { return exists(fl.file("ran-" + id)) })
	free := on.steady(id)
	defer free()
	must(fl.t, os.Remove(fl.file("waits")))
	on.until("its script has ended", func() bool {
		return slices.ContainsFunc(on.scripts.list(), func(at scriptAt) bool { return at.Ended && at.Event == fl.lastStart(id) })
	})
	meanwhile()
}

func (fl *fleet) lastStart(id string) (event uint64) {
	for _, e := range fl.hosts[0].events0() {
		if e.Subject == id && e.Operation == engine.OpStarted {
			event = e.Sequence
		}
	}
	return event
}

func TestAScriptWithoutAPlaceEndsAtItsLimitCountedFromItsStart(t *testing.T) {
	testutil.OnTheRealClock(t, "the script of a secret, of the pool or of a check is held")
	const limit = 5 * time.Second
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.holdsUp("5s")
	a := fl.hosts[0]
	fl.ready()
	fl.allKeepOne("a-value-of-one-4722")
	write(t, fl.file("hangs"), "")
	for _, c := range []struct{ workflow, gate, why string }{
		{"small", "", "it was tried twice: first the limit of 5s for work without a place ran out; then the limit of 5s for work without a place ran out"},
		{"judged", "slow", "slow cannot: it was tried twice: first the limit of 5s ran out; then the limit of 5s ran out"},
	} {
		write(t, fl.file("shut"), "")
		ids := fl.onBoth(c.workflow, c.gate)
		time.Sleep(limit + time.Second)
		opened := time.Now()
		must(t, os.Remove(fl.file("shut")))
		for _, id := range ids {
			a.until(id+" leaves its step", func() bool { return a.itemNow(id).Step != "first" })
			if it := a.itemNow(id); it.Step != "held" || it.Last.Reason != c.why {
				t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
			}
			pids := strings.Fields(read(t, fl.stage, "ran-"+id))
			if len(pids) != 2 {
				t.Errorf("the script of %s ran as %q", id, pids)
			}
			for _, said := range pids {
				pid, err := strconv.Atoi(said)
				must(t, err)
				if !dead(pid) {
					t.Errorf("the script of %s still runs as %d", id, pid)
				}
			}
			var who []string
			for _, begun := range a.did(id, engine.OpStarted) {
				if begun.NoPlace {
					who = append(who, begun.Worker)
				}
			}
			if len(who) != 2 || who[0] != who[1] {
				t.Errorf("%s was tried on %q", id, who)
			}
			for _, e := range a.events0() {
				if e.Subject != id || e.Operation != engine.OpFinished || !strings.Contains(e.Evidence, "ran out") {
					continue
				}
				at, err := time.Parse(time.RFC3339Nano, e.At)
				must(t, err)
				if at.Before(opened.Add(limit)) {
					t.Errorf("the script of %s could start at %s and was ended at %s", id, opened, at)
				}
			}
		}
	}
	if exists(fl.file("together")) {
		t.Errorf("a second try began before the first had ended: %s", read(t, fl.stage, "together"))
	}
}

func TestWorkOnAnotherMachineEndsWhenItsScriptDoesNotStartOrItsResultDoesNotCome(t *testing.T) {
	testutil.OnTheRealClock(t, "the script of a secret, of the pool or of a check is held")
	s := newSite(t, cloudtest.Migrated(t))
	s.around = 20 * time.Second
	fl := s.holdsUp("1m")
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	b.keeps("a-value-of-one-4723")
	stuck := func(id, why string) {
		t.Helper()
		a.until(id+" is stuck", func() bool { return a.itemNow(id).Step == "held" })
		if it := a.itemNow(id); it.Last.Reason != why {
			t.Errorf("%s is stuck: %s", id, it.Last.Reason)
		}
	}
	write(t, fl.file("shut"), "")
	a.raiseAs("sto_first", "child", "small")
	stuck("sto_first", "it was tried twice: first its script did not start within 20s; then its script did not start within 20s")
	must(t, os.Remove(fl.file("shut")))
	if exists(fl.file("ran-sto_first")) {
		t.Error("the script ran")
	}
	fl.reportsLate("sto_late", b, func() {
		a.until("the prime hears that the script has ended", func() bool {
			b.share.hurry.Store(true)
			a.share.hurry.Store(true)
			return slices.Contains(a.scriptsOf("host 2"), scriptAt{Event: fl.lastStart("sto_late"), Ended: true})
		})
		stuck("sto_late", "slow cannot: it was tried twice: first its script ended, and its result did not come within 20s; then its script did not start within 20s")
	})
	for _, id := range []string{"sto_first", "sto_late"} {
		for _, begun := range a.did(id, engine.OpStarted) {
			if begun.NoPlace && begun.Worker != "host 2" {
				t.Errorf("%s ran on %s", id, begun.Worker)
			}
		}
	}
}

func (m *member) endsOf(id, gate string) (ends []engine.Result) {
	m.t.Helper()
	return slices.DeleteFunc(resultsIn(m.t, m.events0(), id), func(r engine.Result) bool { return r.Gate != gate || r.Reason == "it is so" })
}

func TestTheSecondTryStartsFromTheSameRevisionWhateverTheFirstLeft(t *testing.T) {
	t.Parallel()
	const light = "no_place = true\nlimit = \"4s\"\nsecrets = [\"ONE\"]\n"
	starts := "echo \"$(git rev-parse HEAD) $(git status --porcelain | wc -l) $(ls half loose 2>/dev/null | wc -l)\" >> $stage/began-$SATELLE_ITEM\n" +
		"if [ $(wc -l < $stage/began-$SATELLE_ITEM) = 1 ]; then\n\techo half > half\n\tgit add half\n\tgit commit --quiet -m half\n\tgit rev-parse HEAD > $stage/half-$SATELLE_ITEM\n\techo loose > loose\n" + hangs + "fi\n"
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n"
	}
	for at, where := range []string{"the prime", "another machine"} {
		t.Run("on "+where, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				fl := s.fleet(2, theSecret, map[string]string{
					"small.toml":  flow("small", "command = \"make\"\n"+light),
					"pushed.toml": flow("pushed", "command = \"make\"\nbefore_push = [\"clean\"]\n"+light),
					"judged.toml": flow("judged", "command = \"small\"\ngates = [\"messy\"]\n"),
					"rules.toml":  "[gates.messy]\ncommand = \"messy\"\n" + light + "[gates.clean]\ncommand = \"clean\"\n" + onlyRule,
				}, map[string]string{
					"one": readsOne, "messy": starts, "make": starts + "echo whole > whole\ngit add whole\ngit commit --quiet -m whole\n",
					"clean": "git rev-parse HEAD >> $stage/judged-$SATELLE_ITEM\n",
				})
				a, on := fl.hosts[0], fl.hosts[at]
				fl.ready()
				on.keeps("a-value-of-one-4724")
				for _, c := range []struct{ workflow, gate string }{{"small", ""}, {"pushed", ""}, {"judged", "messy"}} {
					if c.gate != "" && on == a {
						continue
					}
					id := "sto_" + c.workflow
					a.raiseAs(id, "child", c.workflow)
					a.until(id+" leaves its step", func() bool { return a.itemNow(id).Step != "first" })
					it, half := a.itemNow(id), strings.TrimSpace(read(t, fl.stage, "half-"+id))
					if it.Step != "last" {
						t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
					}
					began := strings.Split(strings.TrimSpace(read(t, fl.stage, "began-"+id)), "\n")
					if len(began) != 2 || began[0] != began[1] || !strings.HasSuffix(began[1], " 0 0") {
						t.Errorf("the tries of %s began at %q", id, began)
					}
					ends := a.endsOf(id, c.gate)
					if len(ends) != 2 || !ends[0].Again || !ends[0].Overran || ends[0].After != nil || len(ends[0].BeforePush) != 0 || ends[1].Verdict != engine.Passed {
						t.Errorf("the tries of %s ended with %+v", id, ends)
					}
					for _, begun := range a.did(id, engine.OpStarted) {
						if begun.NoPlace && begun.Worker != on.me() {
							t.Errorf("%s ran on %s", id, begun.Worker)
						}
					}
					for _, e := range a.events0() {
						if strings.Contains(e.Evidence, half) {
							t.Errorf("the ledger names what the first try of %s committed: %s", id, e.Evidence)
						}
					}
					if has(t, fl.bare, half) {
						t.Errorf("what the first try of %s committed is at the remote", id)
					}
					if c.gate == "" && (!has(t, fl.bare, it.Revision.ID) || git(t, fl.bare, "ls-tree", "--name-only", it.Revision.ID, "half", "whole") != "whole") {
						t.Errorf("the remote does not hold the work of the second try of %s at %s", id, it.Revision.ID)
					}
					if c.workflow == "pushed" && strings.TrimSpace(read(t, fl.stage, "judged-"+id)) != it.Revision.ID {
						t.Errorf("the gate before the push judged %q and not %s alone", read(t, fl.stage, "judged-"+id), it.Revision.ID)
					}
				}
			})
		})
	}

	w := newStepped(t, flow("small", "command = \"small\"\ngates = [[\"messy\", \"beside\"]]\n"), "workflows/rules.toml",
		"[gates.messy]\ncommand = \"small\"\nno_place = true\n[gates.beside]\ncommand = \"small\"\n"+onlyRule)
	p := w.story("sto_1", "child")
	old := w.recorded("sto_1").ID
	w.works(t.Context(), "sto_1", verdictOf(engine.Passed))
	ends := func(a engine.Action, r engine.Report) {
		t.Helper()
		if r.Now != nil && r.Now.ID != old {
			t.Errorf("gate %s ends at %s and not at %s", a.Gate, r.Now.ID, old)
		}
		must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Gate: a.Gate, Attempt: a.Attempt, Revision: old, Report: r}, satelle))
	}
	messy := func() engine.Report {
		w.commit(p, "half")
		write(t, filepath.Join(p.dir, "loose"), "loose\n")
		return engine.Report{Verdict: engine.Cannot, Reason: "slow", Overran: true}
	}
	beside, first := w.beginGate("sto_1", "beside", w.me()), w.beginGate("sto_1", "messy", w.me())
	stands := func(context.Context, engine.Action) (engine.Report, error) {
		found, _ := w.turns.LoadOrStore("sto_1", &turn{})
		done, err := found.(*turn).command(func() error { return nil })
		must(t, err)
		defer done()
		write(t, filepath.Join(p.dir, "mine"), "mine\n")
		ends(first, w.runner(func(context.Context, engine.Action) (engine.Report, error) { return messy(), nil }).Run(t.Context(), first))
		if !exists(filepath.Join(p.dir, "mine")) || git(t, p.dir, "rev-parse", "HEAD") != old {
			t.Error("the files of a gate that runs beside it are gone, or the branch is not back")
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}
	ends(beside, w.runner(stands).Run(t.Context(), beside))
	if r := w.itemNow("sto_1").Results["beside#0"]; r.Verdict != engine.Passed || r.Revision.ID != old {
		t.Errorf("the gate beside it has the result %+v", r)
	}

	w.commit(p, "later")
	second := w.beginGate("sto_1", "messy", w.me())
	lock := filepath.Join(w.child, ".git", "refs", "heads", "satelle", "sto_1.lock")
	write(t, lock, "")
	ran := false
	runs := func(context.Context, engine.Action) (engine.Report, error) {
		ran = true
		return messy(), nil
	}
	if r := w.runner(runs).Run(t.Context(), second); ran || r.Lost == "" {
		t.Errorf("with a worktree that cannot be put back the script ran: %t, %+v", ran, r)
	}
	must(t, os.Remove(lock))
	must(t, w.Book.Lapse("sto_1", w.me(), "given back", satelle))
	second = w.beginGate("sto_1", "messy", w.me())
	r := w.runner(runs).Run(t.Context(), second)
	if second.Second == nil || !ran || git(t, p.dir, "rev-parse", "HEAD") != old || exists(filepath.Join(p.dir, "half")) || exists(filepath.Join(p.dir, "loose")) {
		t.Errorf("after the second try ran out the worktree is at %s and holds what it left", git(t, p.dir, "rev-parse", "HEAD"))
	}
	ends(second, r)
	if it := w.itemNow("sto_1"); it.Revision.ID != old || it.Results["messy#0"].Reason != "it was tried twice: first slow; then slow" {
		t.Errorf("the item is at %s with %+v", it.Revision.ID, it.Results["messy#0"])
	}
}

func TestAGateThatCommitsAndRunsOutTwiceEndsOnTheRevisionItWasAskedFor(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newStepped(t, "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"messy\"]\npass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n",
			"workflows/rules.toml", "[gates.messy]\ncommand = \"messy\"\nno_place = true\nlimit = \"2s\"\n"+onlyRule,
			"scripts/messy", "#!/bin/sh\ngit log --format=%s >> ../asked\necho $$ > half\ngit add half\ngit commit --quiet -m half\n"+hangs)
		p := w.story("sto_1", "child")
		old := w.recorded("sto_1")
		w.works(t.Context(), "sto_1", verdictOf(engine.Passed))
		for range 2 {
			w.beginGate("sto_1", "messy", w.me())
			a := w.Book.Begun(func(engine.Action) bool { return true })[0]
			r := w.runner(w.command).Run(t.Context(), a)
			now, err := w.after(t.Context(), a, r)
			must(t, err)
			if at := git(t, p.dir, "rev-parse", "HEAD"); now.ID != old.ID || at != old.ID {
				t.Errorf("after the gate the item is at %s and its branch at %s, and not at %s", now.ID, at, old.ID)
			}
			must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Gate: a.Gate, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, satelle))
		}
		due, err := w.Book.Due()
		must(t, err)
		if len(due) != 1 || due[0].To != "held" || due[0].Reason != "messy cannot: it was tried twice: first the limit of 2s ran out; then the limit of 2s ran out" {
			t.Errorf("after both this is due: %+v", due)
		}
		if asked := read(t, filepath.Dir(p.dir), "asked"); strings.Contains(asked, "half") {
			t.Errorf("the second try began with what the first had committed: %q", asked)
		}
	})
}
