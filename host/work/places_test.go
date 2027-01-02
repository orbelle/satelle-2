package work_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

func TestOneReadingOfTheMachineMovesTheNumberOfEveryFactory(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	one, two := hosttest.NewSmall(t), hosttest.NewSmall(t)
	p := &factory.Places{}
	for _, w := range []*hosttest.Trial{one, two} {
		w.Stories(3)
		w.Parallel("", "")
		w.LentBy(p)
	}
	start := time.Now()
	hosttest.Must(t, p.Joins([]string{one.Root, two.Root}, start))
	hosttest.Stat(t, 0, 0)
	throttled := quota(t, "300000 100000")
	throttled(1)
	hosttest.Must(t, one.Measure(t.Context(), start))
	hosttest.Must(t, two.Measure(t.Context(), start.Add(5*time.Second)))
	for i := 1; i <= 6; i++ {
		at := start.Add(time.Duration(i) * factory.Measuring)
		hosttest.Stat(t, 100*i, 0)
		throttled(1 + i)
		hosttest.Must(t, one.Measure(t.Context(), at))
		hosttest.Stat(t, 100*i, 100*i)
		hosttest.Must(t, two.Measure(t.Context(), at.Add(5*time.Second)))
		a, b := one.Kept(), two.Kept()
		if !reflect.DeepEqual(a.Measures, b.Measures) || a.Number != b.Number || a.Number != []int{3, 3, 3, 3, 2, 2}[i-1] {
			t.Errorf("after %d readings one factory has %d by %+v, and the other %d by %+v", i, a.Number, a.Measures[0], b.Number, b.Measures[0])
		}
		if !strings.HasSuffix(a.Why, holdsBack(3)) || !strings.HasSuffix(b.Why, holdsBack(3)) {
			t.Errorf("after %d readings a quota is used up, and one factory says %q and the other %q", i, a.Why, b.Why)
		}
	}
	t.Run("and the reason of the machine", func(t *testing.T) {
		hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 3\n[load]\npressure.cpu = 30\ndown = \"1m\"\nup = \"1m\"\n")
		p := hosttest.NewPool(t, map[string]int{"a": 3}).Joined("a")
		for i := range 2 {
			throttled(10 + i)
			hosttest.Must(t, p.Measure(p.Now.Add(time.Duration(i)*factory.Measuring)))
		}
		if !strings.HasPrefix(p.Last.Why, "cpu pressure is 90%") || !strings.HasSuffix(p.Last.Why, holdsBack(3)) {
			t.Errorf("a quota is used up, and the machine says %q", p.Last.Why)
		}
	})
}

func TestTheSharedPlacesOfAMachineRiseOnlyWhenAllAreTaken(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	hosttest.Proc(t)
	one, two := hosttest.NewSmall(t), hosttest.NewSmall(t)
	p, now, all := &factory.Places{}, time.Now(), 0
	for _, w := range []*hosttest.Trial{one, two} {
		w.Stories(-1)
		w.Parallel("", "")
	}
	begins := func(lefts map[*hosttest.Trial]int) {
		t.Helper()
		p = &factory.Places{}
		for w, left := range lefts {
			w.LentBy(p)
			text, err := json.Marshal(cloud.Load{At: now, Number: left, Most: left, Dynamic: true})
			hosttest.Must(t, err)
			hosttest.Write(t, w.Runtime(factory.LoadFile), string(text))
			w.Recall(now)
		}
		hosttest.Must(t, p.Joins([]string{one.Root, two.Root}, now))
	}
	takes := func(w *hosttest.Trial, id string) {
		t.Helper()
		w.Count(id, 1)
		if began, err := p.Begins(w.Root, id, now, func() (bool, error) { return true, nil }); err != nil || !began {
			t.Fatalf("%s gets no place: %v", id, err)
		}
	}
	speak := func() {
		t.Helper()
		for _, w := range []*hosttest.Trial{one, two} {
			hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
		}
	}
	after := func(when string, rounds, first, second, machine int) {
		t.Helper()
		for range rounds {
			now, all = now.Add(factory.Measuring), all+100
			hosttest.Stat(t, 0, all)
			for _, w := range []*hosttest.Trial{one, two} {
				hosttest.Must(t, w.Measure(t.Context(), now))
			}
			speak()
			hosttest.Must(t, p.Measure(now))
		}
		number, _ := p.Number()
		if a, b := one.Number(one.ReadConfig()), two.Number(two.ReadConfig()); a != first || b != second || number != machine {
			t.Fatalf("%s the factories have %d and %d and the machine %d, and not %d, %d and %d", when, a, b, number, first, second, machine)
		}
	}
	const up = 2
	begins(map[*hosttest.Trial]int{one: 1, two: 3})
	speak()
	takes(one, "sto_1")
	after("while the first is full and the second idle", 1+up, 2, 3, 3)
	takes(one, "sto_2")
	after("while the first is full again", up, 3, 3, 3)
	after("while a place is free", 3*up, 3, 3, 3)
	takes(two, "sto_1")
	after("with all places taken", up, 4, 4, 4)

	hosttest.Write(t, file, "items = 3\n")
	begins(map[*hosttest.Trial]int{one: 2, two: 1})
	speak()
	after("with places of their own file", 1+4*up, 3, 2, 3)
}

func TestAFactoryGetsNoMoreThanItsOwnLimitsAllow(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 9\n")
	hosttest.Proc(t)
	calm, pressed := hosttest.NewSmall(t), hosttest.NewSmall(t)
	calm.ApplyNow()
	calm.Sets("", "machine_type=dedicated")
	pressed.Stories(3)
	pressed.Parallel("", "")
	p := &factory.Places{}
	start := time.Now()
	hosttest.Must(t, p.Joins([]string{calm.Root, pressed.Root}, start))
	for _, w := range []*hosttest.Trial{calm, pressed} {
		w.LentBy(p)
		hosttest.Must(t, w.Speaks(w.ReadConfig(), false, start))
	}
	for i := range 11 {
		hosttest.Stat(t, 100*i, 0)
		for _, w := range []*hosttest.Trial{calm, pressed} {
			hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
		}
	}
	for _, c := range []struct {
		w    *hosttest.Trial
		id   string
		want string
	}{{pressed, "sto_1", ""}, {pressed, "sto_2", "works on 1 of 1 items"}, {calm, "sto_1", ""}, {calm, "sto_2", ""}, {calm, "sto_3", "works on 2 of 2 items"}} {
		if why := c.w.TakesIn(p, c.id, start); !strings.HasSuffix(why, c.want) || (why == "") != (c.want == "") {
			t.Errorf("%s of the factory with %d items: %q, and not %q", c.id, c.w.ReadConfig().Machine.Most, why, c.want)
		}
	}
}

func TestWorkThatRanOutOfItsLimitBesideAnotherFactoryLowersTheWholeMachine(t *testing.T) {
	hosttest.OwnFolder(t)
	one, two := hosttest.NewSmall(t), hosttest.NewSmall(t)
	now := time.Now()
	for _, w := range []*hosttest.Trial{one, two} {
		w.Stories(-1)
		w.Parallel("", "")
		w.LeftDynamic(5, nil, now)
		w.Recall(now)
	}
	roots := []string{one.Root, two.Root, "fixed"}
	fixed := map[string]bool{}
	begins := func() *factory.Places {
		t.Helper()
		p := &factory.Places{}
		hosttest.Must(t, p.Joins(roots, now))
		for _, w := range []*hosttest.Trial{one, two} {
			w.LentBy(p)
			hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
		}
		hosttest.Must(t, p.Says("fixed", func() factory.AtHand { return factory.AtHand{Busy: slices.Collect(maps.Keys(fixed)), Own: 2, Most: 2} }, now))
		return p
	}
	p := begins()
	takes := func(root, item string) bool {
		t.Helper()
		began, err := p.Begins(root, item, now, func() (bool, error) { return true, nil })
		hosttest.Must(t, err)
		return began
	}
	if !takes(one.Root, "sto_1") {
		t.Fatal("the first item gets no place")
	}
	one.Count("sto_1", 1)
	a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Step: "verify", Gate: "check"}
	h := one.Enter(a, cloud.Lease{})
	ends := one.CountsBeside(t.Context(), h, a)
	for _, item := range []string{"sto_2", "sto_5"} {
		if !takes(two.Root, item) {
			t.Fatalf("the other factory gets no place for %s", item)
		}
		two.Count(item, 1)
	}
	hosttest.Must(t, one.RanOver(t.Context(), factory.OverAt{Hand: h, Of: work.WorkAt(a), Limit: engine.Duration(45 * time.Minute), At: now}))
	ends()

	const own, others = "sto_1 ran out of the limit of 45m0s of gate check at step verify", "an item of another factory ran out of a limit of 45m0s"
	lowered := func(when string) {
		t.Helper()
		for w, want := range map[*hosttest.Trial]string{one: own, two: others} {
			if n := w.Number(w.ReadConfig()); n != 2 {
				t.Errorf("%s a factory has the number %d", when, n)
			}
			why, load := p.May(w.Root, "sto_new", now), w.Kept().Why
			if !strings.Contains(why, want) || !strings.Contains(load, want) {
				t.Errorf("%s it says %q and %q, and not %q", when, why, load, want)
			}
			if text := why + load; w == two && (strings.Contains(text, "sto_1") || strings.Contains(text, "check") || strings.Contains(text, "verify")) {
				t.Errorf("%s the other factory reads what it was: %s", when, text)
			}
		}
	}
	lowered("after the limit")
	if why := p.May(two.Root, "sto_2", now); why != "" {
		t.Errorf("an item that has its place does not go on: %s", why)
	}
	for _, item := range []string{"sto_3", "sto_4"} {
		if fixed[item] = takes("fixed", item); !fixed[item] {
			t.Errorf("a factory with a number does not get its place for %s", item)
		}
	}
	for _, w := range []*hosttest.Trial{one, two} {
		w.Recall(now)
	}
	p = begins()
	lowered("after a restart")

	now = now.Add(45 * time.Minute)
	hosttest.Must(t, p.Says("fixed", func() factory.AtHand { return factory.AtHand{Own: 2, Most: 2} }, now))
	if why := p.May(two.Root, "sto_new", now); strings.Contains(why, "takes at most") {
		t.Errorf("after the time of the limit it says %q", why)
	}
}

func TestAFactoryAloneOnItsMachineHasTheNumberOfItsOwn(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	alone, before := hosttest.NewSmall(t), hosttest.NewSmall(t)
	p := &factory.Places{}
	start := time.Now()
	for _, w := range []*hosttest.Trial{alone, before} {
		w.Stories(3)
		w.Parallel("", "")
		hosttest.Must(t, w.Learn(t.Context()))
		hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, hosttest.Ann))
	}
	hosttest.Must(t, p.Joins([]string{alone.Root}, start))
	alone.LentBy(p)
	type seen struct {
		Number, Items, Of int
		Full, Room, Why   string
		Held              bool
	}
	sees := func(w *hosttest.Trial) (s seen) {
		s.Number = w.Number(w.ReadConfig())
		s.Room, s.Held = w.Room(t.Context(), engine.Action{Item: "sto_2", Step: "first"})
		o := w.Offer(t.Context()).Said()
		s.Items, s.Full = o.Items, o.Full
		if o.Load != nil {
			s.Of, s.Why = o.Load.Number, o.Load.Why
		}
		return s
	}
	busy, numbers := 0, []int{}
	for i, cpu := range slices.Concat([]int{0}, slices.Repeat([]int{100}, 10), slices.Repeat([]int{0}, 10)) {
		busy += cpu
		hosttest.Stat(t, busy, 100*i-busy+100)
		for _, w := range []*hosttest.Trial{alone, before} {
			hosttest.Must(t, w.Measure(t.Context(), start.Add(time.Duration(i)*factory.Measuring)))
			hosttest.Must(t, w.Speaks(w.ReadConfig(), false, time.Now()))
		}
		if i == 1 {
			began, err := p.Begins(alone.Root, "sto_1", time.Now(), func() (bool, error) { alone.Begin("sto_1", factory.Worker); return true, nil })
			hosttest.Must(t, err)
			if !began {
				t.Fatal("a factory alone in the service gets no place")
			}
			before.Begin("sto_1", factory.Worker)
			hosttest.Must(t, alone.Speaks(alone.ReadConfig(), false, time.Now()))
		}
		if i == 2 {
			hosttest.Must(t, alone.Book.Create("sto_3", engine.Created{Title: "Three", Repository: "child"}, hosttest.Ann))
			hosttest.Must(t, before.Book.Create("sto_3", engine.Created{Title: "Three", Repository: "child"}, hosttest.Ann))
			alone.Room(t.Context(), engine.Action{Item: "sto_3", Step: "first"})
			if run := alone.Held()[alone.Me()]["sto_1"][0]; alone.PassesOn(run) {
				t.Error("a factory alone in the service gives up the place of an item whose run ends")
			}
		}
		a, b := sees(alone), sees(before)
		if a != b {
			t.Errorf("after %d readings a factory alone in the service sees %+v, and one without it %+v", i, a, b)
		}
		numbers = append(numbers, a.Number)
	}
	if slices.Max(numbers) != 3 || slices.Min(numbers) != 1 {
		t.Errorf("the number did not move: %v", numbers)
	}
}

func TestAFurtherMarkedGateTakesAPlaceThatFactoriesShare(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 2\n")
	w := hosttest.NewSmall(t)
	files := hosttest.ApartFlow(`"left", "right"`)
	files[factory.MachinesFile] = "max_stories = 2\n"
	w.Put(files)
	w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{w.Root, "other"}, time.Now()))
	other := func(items ...string) {
		t.Helper()
		hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: items, Own: 2, Most: 2} }, time.Now()))
	}
	other()
	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	w.LentBy(p)
	speak := func() {
		t.Helper()
		hosttest.Must(t, w.Speaks(w.ReadConfig(), false, time.Now()))
	}
	speak()
	starts := func(gate string) (engine.Action, bool) {
		t.Helper()
		a := w.Gate("sto_1", gate)
		began, err := sh.Loop.Starts(a, w.Me(), func() (bool, error) { return true, w.Book.Do(a, factory.Satelle, w.Me()) })
		hosttest.Must(t, err)
		return a, began
	}
	takes := func() bool {
		t.Helper()
		began, err := p.Begins("other", "two", time.Now(), func() (bool, error) { return true, nil })
		hosttest.Must(t, err)
		return began
	}
	left, began := starts("left")
	if !began || !takes() {
		t.Fatal("the first gate and the other factory do not get a place each")
	}
	if why, _ := w.Room(t.Context(), w.Gate("sto_1", "right")); !strings.Contains(why, "the places of this machine are taken") {
		t.Errorf("there is room for a further gate: %q", why)
	}
	if _, began := starts("right"); began {
		t.Fatal("a further gate begins without a place")
	}
	other()
	if _, began := starts("right"); !began {
		t.Fatal("a further gate does not get the free place")
	}
	speak()
	if takes() {
		t.Error("the other factory gets a place that a further gate uses")
	}
	hosttest.Must(t, w.Book.Finish(left.Answer(engine.Passed, ""), factory.Satelle))
	speak()
	if !takes() {
		t.Error("the place of a gate that ended is not free")
	}
}

func TestTheTimeOfAPlaceIsThatOfTheLastOfItsRuns(t *testing.T) {
	hosttest.OwnFolder(t)
	w := hosttest.NewSmall(t)
	flow := "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nlimit = \"3h\"\ngates = [[\"left\", \"right\"]]\npass = \"free\"\n" +
		"[steps.free]\ncommand = \"small\"\npass = \"drawn\"\n[steps.drawn]\nagent = \"coder\"\nskill = \"do\"\nlimit = \"9h\"\npass = \"last\"\n[steps.last]\nend = true\n"
	files := hosttest.AgentWork("workflows/small.toml", flow, "workflows/rules.toml", "[gates.left]\ncommand = \"small\"\nlimit = \"1h\"\n[gates.right]\ncommand = \"small\"\nlimit = \"2h\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	w.Put(files)
	w.LentBy(&factory.Places{})
	hosttest.Must(t, w.Pool().Joins([]string{w.Root, "other"}, time.Now()))
	w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), hosttest.Ann))
	ends := func(want time.Duration) {
		t.Helper()
		got := w.RunsEnd()
		end, is := got["sto_1"]
		if left := time.Until(end); !is || len(got) != 1 || want == 0 && !end.IsZero() || want != 0 && (left > want+time.Minute || left < want-time.Minute) {
			t.Errorf("its runs end at the latest at %v, in %s, and not in %s", got, left, want)
		}
	}
	passes := func(a engine.Action) {
		t.Helper()
		hosttest.Must(t, w.Book.Finish(a.Answer(engine.Passed, ""), factory.Satelle))
	}
	step := w.Begin("sto_1", factory.Worker)
	ends(3 * time.Hour)
	passes(step)
	left, right := w.BeginGate("sto_1", "left", factory.Worker), w.BeginGate("sto_1", "right", factory.Worker)
	ends(2 * time.Hour)
	passes(right)
	ends(time.Hour)
	passes(left)
	w.Begin("sto_1", "")
	passes(w.Begin("sto_1", factory.Worker))
	w.Begin("sto_1", "")
	c, err := w.AgentsFor(t.Context(), engine.Action{Item: "sto_1", Agent: "coder"})
	hosttest.Must(t, err)
	w.Begin("sto_1", factory.Worker)
	ends(time.Duration(c["coder"].Limit))
}

func TestAFactoryThatMayNotBeginGetsNoTurn(t *testing.T) {
	step := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindCommand, Command: "small"}
	for name, stops := range map[string]func(w *hosttest.Trial, a *engine.Action){
		"nothing stops it": func(*hosttest.Trial, *engine.Action) {},
		"max_stories":      func(w *hosttest.Trial, _ *engine.Action) { w.Sets(factory.Hostname(), "max_stories=0") },
		"a role": func(w *hosttest.Trial, _ *engine.Action) {
			w.Put(map[string]string{"workflows/rules.toml": hosttest.RoleList + "[[workflows.rule]]\nworkflow = \"small\"\n",
				factory.MachinesFile: fmt.Sprintf("max_stories = 3\n[machines.%q]\ncan_run = [\"orchestrator\"]\n", factory.Hostname())})
		},
		"a group": func(w *hosttest.Trial, _ *engine.Action) {
			hosttest.Write(w.T, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[[groups]]\nname = \"heavy\"\nsteps = [\"first\"]\nat_once = 1\n[[workflows.rule]]\nworkflow = \"small\"\n")
			hosttest.Git(w.T, w.Root, "commit", "--quiet", "-am", "Limit a group")
			w.ApplyNow()
			hosttest.Must(w.T, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
			w.Begin("sto_2", factory.Worker)
		},
		"the number of its heavy gates": func(w *hosttest.Trial, a *engine.Action) {
			w.Put(hosttest.WithHeavy(`"whole"`, ""))
			w.Begin(a.Item, "")
			hosttest.Must(w.T, w.Book.Revise(a.Item, engine.Revision{ID: "r1"}, hosttest.Ann))
			w.SentStories("sto_2")
			w.BeginGate("sto_2", "whole", factory.Worker)
			w.Sets("", "heavy_gates=1")
			*a = w.Gate(a.Item, "whole")
			w.Pool().Passes(w.Root, a.Item)
		},
		"the pace of the factory": func(w *hosttest.Trial, _ *engine.Action) {
			hosttest.Must(w.T, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child"}, hosttest.Ann))
			w.Begin("sto_2", "host 9")
			w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 1\n")
			w := hosttest.NewSmall(t)
			w.Stories(3)
			hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Three")
			w.ApplyNow()
			w.CheckPasses()
			hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
			p := &factory.Places{}
			hosttest.Must(t, p.Joins([]string{w.Root, "busy"}, time.Now()))
			for _, root := range []string{w.Root, "busy"} {
				hosttest.Must(t, p.Says(root, func() factory.AtHand { return factory.AtHand{Own: 1, Most: 1} }, time.Now()))
			}
			if began, err := p.Begins("busy", "1", time.Now(), func() (bool, error) { return true, nil }); !began || err != nil {
				t.Fatal("the busy factory gets no place", err)
			}
			program, err := os.Executable()
			hosttest.Must(t, err)
			sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
			hosttest.Must(t, err)
			w.LentBy(p)
			hosttest.Must(t, w.Speaks(w.ReadConfig(), false, time.Now()))
			if who, full := sh.Loop.Take(step); who != "" || len(full) == 0 {
				t.Fatalf("the item goes to %q, and %v are full", who, full)
			}
			a := step
			stops(w, &a)
			who, _ := sh.Loop.Take(a)
			o, _ := w.Waits.Load("sto_1")
			free := name == "nothing stops it"
			if named := slices.Contains(o.(factory.Obstacle).At, w.Me()); who != "" || named != free {
				t.Errorf("the item goes to %q, and that this machine lacks only a place is %t: %+v", who, named, o)
			}
			if passed := p.PassesOn("busy", "1", time.Now(), func() bool { return false }); passed != free {
				t.Errorf("the place passes on: %t", passed)
			}
		})
	}
	t.Run("a worker that the prime does not name", func(t *testing.T) {
		hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 1\n")
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		p := &factory.Places{}
		hosttest.Must(t, p.Joins([]string{w.Root, "busy"}, time.Now()))
		for _, root := range []string{w.Root, "busy"} {
			hosttest.Must(t, p.Says(root, func() factory.AtHand { return factory.AtHand{Own: 1, Most: 1} }, time.Now()))
		}
		_, err := p.Begins("busy", "1", time.Now(), func() (bool, error) { return true, nil })
		hosttest.Must(t, err)
		w.LentBy(p)
		for _, c := range []struct {
			at     map[string][]string
			passes bool
		}{{map[string][]string{}, false}, {map[string][]string{"sto_1": {"host 3"}}, false}, {map[string][]string{"sto_1": {"host 2"}}, true}} {
			text, err := hosttest.OfferText(factory.Offer{Items: 1, Places: []string{"sto_1"}, PlacesAt: c.at})
			hosttest.Must(t, err)
			w.Role.Set(false, true, 0, time.Time{})
			w.Role.Know([]cloud.Host{{ID: 1, Prime: true, Serves: true, Offer: text}, {ID: 2, This: true, Serves: true}})
			hosttest.Must(t, w.KeepPlaces(t.Context(), time.Now()))
			if passed := p.PassesOn("busy", "1", time.Now(), func() bool { return false }); passed != c.passes {
				t.Errorf("of a prime that names %v a place passes on: %t", c.at, passed)
			}
		}
	})
}
