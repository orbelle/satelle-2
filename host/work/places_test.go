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
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

type pooled struct {
	*factory.Places
	t    *testing.T
	now  time.Time
	busy map[string][]string
	own  map[string]int
	low  map[string]bool
	back map[string]string
	said []string
	ends map[string]map[string]time.Time
	full map[string]int
}

func newPool(t *testing.T, own map[string]int) *pooled {
	t.Helper()
	p := &pooled{Places: &factory.Places{}, t: t, now: time.Now(), busy: map[string][]string{}, own: own}
	p.Places.Tell = func(what string) { p.said = append(p.said, what) }
	return p
}

func (p *pooled) joined(roots ...string) *pooled {
	p.t.Helper()
	hosttest.Must(p.t, p.Joins(roots, p.now))
	for _, root := range roots {
		p.speak(root)
	}
	return p
}

func (p *pooled) speak(root string) {
	p.t.Helper()
	hosttest.Must(p.t, p.Says(root, func() factory.AtHand {
		return factory.AtHand{Busy: p.busy[root], Own: p.own[root], Most: p.own[root], Ends: p.ends[root], Short: p.low[root], Hold: p.back[root], Less: p.full[root] != 0, Full: p.full[root]}
	}, p.now))
}

func (p *pooled) takes(root, item string) bool {
	p.t.Helper()
	began, err := p.Begins(root, item, p.now, func() (bool, error) { p.busy[root] = append(p.busy[root], item); return true, nil })
	hosttest.Must(p.t, err)
	return began
}

func (p *pooled) finishes(root, item string) {
	p.t.Helper()
	p.busy[root] = slices.DeleteFunc(p.busy[root], func(id string) bool { return id == item })
	p.speak(root)
}

func (p *pooled) runEnds(root, item string) bool {
	p.t.Helper()
	passed := p.PassesOn(root, item, p.now, func() bool { return false })
	if passed {
		p.busy[root] = slices.DeleteFunc(p.busy[root], func(id string) bool { return id == item })
	}
	p.speak(root)
	return passed
}

func (p *pooled) holds(root string, want ...string) {
	p.t.Helper()
	s, err := factory.ReadSharing()
	hosttest.Must(p.t, err)
	if !slices.Equal(s.Held[root], want) {
		p.t.Errorf("%s holds %v, and not %v", root, s.Held[root], want)
	}
}

func (p *pooled) count() (n int) {
	for _, items := range p.busy {
		n += len(items)
	}
	return n
}

func (p *pooled) has() (number, most int) {
	p.t.Helper()
	s, err := factory.ReadSharing()
	hosttest.Must(p.t, err)
	return s.Load.Number, s.Load.Most
}

func (p *pooled) refused(root, item, want string) {
	p.t.Helper()
	if why := p.May(root, item, p.now); why == "" || !strings.Contains(why, want) {
		p.t.Errorf("%s is refused a place for %s with %q, and not %q", root, item, why, want)
	}
}

func TestTheFactoriesOfAMachineNeverHoldMoreThanItsPlaces(t *testing.T) {
	hosttest.OwnFolder(t)
	const most, each = 3, 25
	own := map[string]int{"a": most, "b": 2, "c": most, "d": 1}
	p := newPool(t, own).joined("a", "b", "c", "d")
	var mu sync.Mutex
	at, all, peak := map[string][]string{}, 0, 0
	look := func(root string) func() factory.AtHand {
		return func() factory.AtHand {
			mu.Lock()
			defer mu.Unlock()
			return factory.AtHand{Busy: slices.Clone(at[root]), Own: own[root], Most: own[root]}
		}
	}
	var work sync.WaitGroup
	for root := range own {
		for n := range 3 {
			work.Go(func() {
				for i := range each {
					item := fmt.Sprintf("%d-%d", n, i)
					for began := false; !began; {
						var err error
						began, err = p.Begins(root, item, p.now, func() (bool, error) {
							mu.Lock()
							defer mu.Unlock()
							at[root], all = append(at[root], item), all+1
							peak = max(peak, all)
							return true, nil
						})
						if err != nil {
							t.Error(err)
						}
						if !began {
							time.Sleep(time.Millisecond)
						}
					}
					if err := p.Says(root, look(root), p.now); err != nil {
						t.Error(err)
					}
					mu.Lock()
					at[root], all = slices.DeleteFunc(at[root], func(id string) bool { return id == item }), all-1
					mu.Unlock()
					if err := p.Says(root, look(root), p.now); err != nil {
						t.Error(err)
					}
				}
			})
		}
	}
	work.Wait()
	if peak > most {
		t.Errorf("%d items were at work, and the machine has %d places", peak, most)
	}

	for _, root := range []string{"a", "c"} {
		for i := range 2 {
			if item := fmt.Sprintf("fall-%d", i); p.count() < most && !p.takes(root, item) {
				t.Fatalf("%s gets no place for %s", root, item)
			}
		}
	}
	p.own = map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}
	for root := range p.own {
		p.speak(root)
	}
	highest := most
	for i := range 40 {
		roots := []string{"a", "b", "c", "d"}
		root := roots[i%4]
		p.May(root, "next", p.now)
		if at := slices.Clone(p.busy[root]); len(at) != 0 && i%3 != 0 {
			p.runEnds(root, at[0])
		} else if len(at) != 0 {
			p.finishes(root, at[0])
		}
		for _, other := range roots {
			if len(p.busy[other]) == 0 {
				p.takes(other, fmt.Sprintf("round-%d", i))
			}
		}
		if n := p.count(); n > highest {
			t.Fatalf("after %d runs %d places are held, and before there were %d", i+1, n, highest)
		} else {
			highest = max(n, 1)
		}
	}
	for root := range p.own {
		p.busy[root] = nil
		p.speak(root)
	}
	p.now = p.now.Add(factory.WishLasts + time.Second)
	if began, err := p.Begins("a", "refused", p.now, func() (bool, error) { return false, nil }); began || err != nil {
		t.Errorf("what did not begin holds a place: %v", err)
	}
	p.Passes("a", "refused")
	if !p.takes("b", "one") || p.takes("c", "two") {
		t.Error("a place that was not used is lost, or was given twice")
	}

	late := newPool(t, map[string]int{"b": 2, "new": 2})
	late.busy["b"] = []string{"one"}
	hosttest.Must(t, late.Joins([]string{"b", "new"}, late.now))
	late.speak("new")
	late.refused("new", "three", "not known yet")
	late.now = late.now.Add(factory.Unspoken)
	if !late.takes("new", "three") || late.takes("new", "four") {
		t.Error("a factory that does not speak keeps the others from their places, or loses the place that it had")
	}
}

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
		p := newPool(t, map[string]int{"a": 3}).joined("a")
		for i := range 2 {
			throttled(10 + i)
			hosttest.Must(t, p.Measure(p.now.Add(time.Duration(i)*factory.Measuring)))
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

func TestAFactoryWithNoPlaceComesFirstAndTheRestGoRoundByTurn(t *testing.T) {
	hosttest.OwnFolder(t)
	p := newPool(t, map[string]int{"busy": 4, "other": 4, "small": 1}).joined("busy", "other", "small")
	for _, item := range []string{"1", "2", "3", "4"} {
		if !p.takes("busy", item) {
			t.Fatalf("a place that nobody else wishes for is not given for %s", item)
		}
	}
	p.refused("busy", "5", "this factory holds 4 and others hold 0")
	p.refused("other", "1", "it has 4, this factory holds 0 and others hold 4")
	p.refused("small", "1", "others hold 4")
	p.finishes("busy", "1")
	p.refused("busy", "5", "goes to another factory")
	if !p.takes("other", "1") {
		t.Fatal("a factory with no place does not get the first that is free")
	}
	p.finishes("busy", "2")
	p.refused("busy", "5", "goes to another factory")
	p.refused("other", "2", "goes to another factory")
	if !p.takes("small", "1") {
		t.Fatal("a second place was given before each has its first")
	}
	for i, root := range []string{"busy", "other", "busy"} {
		waits := map[string]string{"busy": "other", "other": "busy"}[root]
		item := fmt.Sprint(10 + i)
		p.May(root, item, p.now)
		p.May(waits, item, p.now)
		p.finishes("busy", []string{"3", "4", "10"}[i])
		if p.takes(waits, item) || !p.takes(root, item) {
			t.Fatalf("place %d does not go to %s", i, root)
		}
	}

	idle := newPool(t, map[string]int{"idle": 1, "ready": 1}).joined("idle", "ready")
	for range 3 {
		if why := idle.May("idle", "1", idle.now); why != "" {
			t.Fatal(why)
		}
		idle.refused("ready", "1", "goes to another factory")
		idle.now = idle.now.Add(factory.Untaken / 3)
	}
	idle.May("idle", "1", idle.now)
	if !idle.takes("ready", "1") {
		t.Error("a factory that does not use its turn keeps the place from another")
	}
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

func TestTheFileOfTheMachineSetsItsPlacesAndLimits(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	hosttest.Proc(t)
	hosttest.Stat(t, 0, 0)
	busy, all := 0, 0
	var p *pooled
	reads := func(cpu, number, most int) {
		t.Helper()
		p.now, busy, all = p.now.Add(factory.Measuring), busy+cpu, all+100
		hosttest.Stat(t, busy, all-busy)
		hosttest.Must(t, p.Measure(p.now))
		if n, m := p.has(); n != number || m != most {
			t.Fatalf("the machine has %d of at most %d places, and not %d of %d: %s", n, m, number, most, p.Last.Why)
		}
	}
	own := map[string]int{"a": 2, "b": 5}
	p = newPool(t, own).joined("a", "b")
	hosttest.Must(t, p.Measure(p.now))
	reads(100, 5, 5)
	hosttest.Write(t, file, "items = 3\n")
	reads(100, 3, 3)
	for text, want := range map[string]string{"items = 7\ncolour = \"red\"\n": "unknown key colour", "[load]\ncpu = 80\n": "items is missing", "items = 7\n[load]\ncpu = 80\n": "needs down and up"} {
		p.said = nil
		hosttest.Write(t, file, text)
		reads(100, 3, 3)
		reads(100, 3, 3)
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		if !strings.Contains(s.Fault, want) || len(p.said) != 1 || !strings.Contains(p.said[0], want) {
			t.Errorf("of a wrong file it says %q, and status %q", p.said, s.Fault)
		}
	}
	hosttest.Write(t, file, "items = 4\n[load]\ncpu = 80\ndown = \"15s\"\nup = \"30s\"\n")
	reads(100, 4, 4)
	reads(100, 3, 4)
	reads(100, 3, 4)
	reads(100, 2, 4)
	if p.Fault != "" {
		t.Errorf("a file that was mended has the fault %s", p.Fault)
	}
	before := p.now
	for after, want := range map[time.Duration]int{factory.Remembered - time.Minute: 2, factory.Remembered + time.Minute: 1} {
		kept := hosttest.Read(t, filepath.Dir(file), "factories/"+factory.PlacesFile)
		p = newPool(t, own)
		p.now = before.Add(after)
		p.joined("a", "b")
		if n, m := p.has(); n != want || m != 4 {
			t.Errorf("started again after %s it has %d of %d places, and not %d", after, n, m, want)
		}
		hosttest.Write(t, filepath.Join(filepath.Dir(file), "factories", factory.PlacesFile), kept)
	}
	p = newPool(t, own)
	p.now = before
	p.joined("a", "b")
	hosttest.Must(t, p.Measure(p.now))
	reads(0, 2, 4)
	reads(0, 2, 4)
	reads(0, 3, 4)
	hosttest.Must(t, os.Remove(file))
	reads(0, 5, 5)
}

func TestWorkThatRunsKeepsItsPlaceWhenTheNumberFallsOrAnotherWaits(t *testing.T) {
	hosttest.OwnFolder(t)
	p := newPool(t, map[string]int{"busy": 3, "small": 1}).joined("busy", "small")
	for _, item := range []string{"1", "2", "3"} {
		p.takes("busy", item)
	}
	p.own["busy"] = 2
	p.speak("busy")
	p.refused("small", "1", "it has 2, this factory holds 0 and others hold 3")
	holds := func(want ...string) {
		t.Helper()
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		if !slices.Equal(s.Held["busy"], want) {
			t.Errorf("the busy factory holds %v, and not %v", s.Held["busy"], want)
		}
	}
	holds("1", "2", "3")
	if !p.takes("busy", "2") {
		t.Error("an item that has its place does not go on")
	}
	p.busy["busy"] = []string{"1", "2", "3"}
	p.finishes("busy", "1")
	holds("2", "3")
	p.refused("busy", "4", "are taken")
	if !p.takes("small", "1") {
		t.Error("the place that was given up does not go to the factory that waits")
	}
	holds("2", "3")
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

func TestTheFirstRunThatEndsGivesItsPlaceToAFactoryThatHoldsNone(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 4\n")
	p := newPool(t, map[string]int{"busy": 4, "one": 1, "two": 1}).joined("busy", "one", "two")
	p.Looks()
	for _, item := range []string{"1", "2", "3", "4"} {
		if !p.takes("busy", item) {
			t.Fatalf("there is no place for %s", item)
		}
	}
	p.File.Items = 1
	if p.runEnds("busy", "1") {
		t.Fatal("a place passes on, and nobody waits for one")
	}
	p.refused("one", "a", "it has 1, this factory holds 0 and others hold 4")
	p.refused("two", "a", "it has 1, this factory holds 0 and others hold 4")
	if p.PassesOn("busy", "1", p.now, func() bool { return true }) {
		t.Error("an item gives up its place while another run of it goes on")
	}
	if !p.runEnds("busy", "2") {
		t.Fatal("the first run that ends does not give up its place")
	}
	p.holds("busy", "1", "3", "4")
	p.refused("two", "a", "it has 1, this factory holds 0 and others hold 3")
	p.refused("busy", "2", "it has 1, this factory holds 3 and others hold 0")
	if !p.takes("one", "a") || p.takes("one", "b") {
		t.Fatal("the factory that waited the longest gets no place, or more than one")
	}
	if !p.runEnds("busy", "3") || !p.takes("two", "a") {
		t.Fatal("the next factory does not get the next place")
	}
	p.holds("busy", "1", "4")

	p.May("one", "b", p.now)
	if p.runEnds("busy", "1") {
		t.Error("a factory that holds a place gets another one by a turn")
	}
	p.finishes("one", "a")
	p.refused("one", "b", "others hold 3")
	p.finishes("busy", "1")
	p.May("busy", "2", p.now)
	if !p.takes("one", "b") {
		t.Error("a factory that gave up its last place gets no turn")
	}

	p.finishes("one", "b")
	p.finishes("two", "a")
	p.May("two", "b", p.now)
	p.finishes("busy", "4")
	p.holds("busy")
	p.busy["busy"] = nil
	if !p.takes("busy", "5") {
		t.Fatal("a machine with a free place gives none")
	}
}

func TestATurnAfterALimitRanOutTakesNoMorePlacesThanThatAllows(t *testing.T) {
	hosttest.OwnFolder(t)
	p := newPool(t, map[string]int{"busy": 5, "other": 5, "small": 5})
	p.full = maps.Clone(p.own)
	p.joined("busy", "other", "small")
	if !p.takes("busy", "1") || !p.takes("busy", "2") || !p.takes("other", "1") {
		t.Fatal("the machine does not give three places")
	}
	hosttest.Must(t, p.Lowers("busy", cloud.Fewer{Most: 2, Until: p.now.Add(45 * time.Minute), For: []cloud.Overran{{Item: "1", Of: "step first", Limit: "45m0s"}}}, p.now))
	p.refused("small", "a", "no time can be told, because more places are held than the machine takes now")
	if p.runEnds("busy", "1") {
		t.Error("a place passes on while more are held than the limit that ran out allows")
	}
	p.finishes("busy", "1")
	p.refused("small", "a", "an item of another factory ran out of a limit of 45m0s")
	if !p.runEnds("busy", "2") {
		t.Fatal("a factory that holds none gets no turn within the number")
	}
	p.refused("busy", "2", "1 ran out of the limit of 45m0s of step first")
	if !p.takes("small", "a") || p.takes("small", "b") {
		t.Error("the factory with the turn gets no place, or more than one")
	}
	if p.count() != 2 {
		t.Errorf("%d places are held", p.count())
	}
}

func TestATurnThatIsNotUsedGoesToTheNextFactory(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 2\n")
	p := newPool(t, map[string]int{"busy": 2, "one": 1, "two": 1}).joined("busy", "one", "two")
	p.Looks()
	if !p.takes("busy", "1") || !p.takes("busy", "2") {
		t.Fatal("the busy factory does not get both places")
	}
	p.File.Items = 1
	asks := func() (gets []string) {
		for _, root := range []string{"one", "two"} {
			if p.May(root, "a", p.now) == "" {
				gets = append(gets, root)
			}
		}
		return gets
	}
	asks()
	if !p.runEnds("busy", "1") {
		t.Fatal("no turn is given")
	}
	first := asks()
	for range 4 {
		p.now = p.now.Add(factory.Untaken / 4)
		asks()
	}
	next := asks()
	if len(first) != 1 || len(next) != 1 || first[0] == next[0] {
		t.Fatalf("the turn was that of %v, was not used, and is now that of %v", first, next)
	}
	p.now = p.now.Add(factory.WishLasts)
	asks()
	hosttest.Must(t, p.Joins([]string{"new"}, p.now))
	for range 3 {
		p.now = p.now.Add(factory.Untaken / 4)
		if got := asks(); len(got) != 0 {
			t.Fatalf("%v may begin before it is known what still runs", got)
		}
	}
	p.speak("new")
	if got := asks(); !slices.Equal(got, next) {
		t.Errorf("%v lost its turn while nothing could begin, and now it is that of %v", next, got)
	}
	if !p.takes(next[0], "a") || p.count() != 2 {
		t.Errorf("%v cannot use its turn, and %d places are held", next, p.count())
	}
}

func TestATurnIsGivenWhicheverLimitHoldsTheMachineBack(t *testing.T) {
	load := map[string]string{"cpu": "cpu = 50", "memory": "memory = 50", "cpu pressure": "pressure.cpu = 50", "memory pressure": "pressure.memory = 50", "io pressure": "pressure.io = 50"}
	for name, limit := range load {
		t.Run(name, func(t *testing.T) {
			hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 2\n[load]\n"+limit+"\ndown = \"15s\"\nup = \"1h\"\n")
			hosttest.Proc(t)
			p := newPool(t, map[string]int{"busy": 2, "small": 1}).joined("busy", "small")
			for i := range 9 {
				hosttest.Stat(t, 100*i, 0)
				hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 2000 kB\nMemFree: 1 kB\nMemAvailable: 20 kB\n")
				for _, of := range []string{"cpu", "memory", "io"} {
					hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", of), "some avg10=90.00 avg60=90.00 avg300=0.00 total=1\n")
				}
				if i == 0 {
					for _, item := range []string{"1", "2"} {
						for range 9 {
							p.now = p.now.Add(factory.Measuring)
							hosttest.Must(t, p.Measure(p.now))
							p.Gauge.Governor.Number = 2
							if p.takes("busy", item) {
								break
							}
						}
					}
				}
				p.now = p.now.Add(factory.Measuring)
				hosttest.Must(t, p.Measure(p.now))
			}
			short, want := strings.HasPrefix(name, "memory"), 1
			if short {
				want = 2
			}
			if n, _ := p.has(); n != want || p.count() != 2 {
				t.Fatalf("the machine has %d places in force, and %d are held", n, p.count())
			}
			p.refused("small", "a", fmt.Sprintf("it has %d", want))
			hosttest.Must(t, p.Joins([]string{"new"}, p.now))
			if p.runEnds("busy", "1") {
				t.Error("a place passes on while it is not known what still runs")
			}
			p.speak("new")
			if short {
				p.refused("small", "a", "none passes on to this factory while the machine is short of memory")
				if p.runEnds("busy", "1") {
					t.Error("a place passes on while the machine is short of memory")
				}
				hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 2000 kB\nMemFree: 1900 kB\nMemAvailable: 1900 kB\n")
				hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "memory"), "some avg10=0.00 avg60=0.00 avg300=0.00 total=1\n")
				for range 1 + factory.Easing/factory.Measuring {
					p.now = p.now.Add(factory.Measuring)
					hosttest.Must(t, p.Measure(p.now))
				}
				p.refused("small", "a", "it has 2")
			}
			if !p.runEnds("busy", "1") || !p.takes("small", "a") {
				t.Error("no place passes on")
			}
		})
	}
	t.Run("the memory of one factory's own limits", func(t *testing.T) {
		hosttest.OwnFolder(t)
		p := newPool(t, map[string]int{"busy": 2, "small": 1, "other": 1})
		p.low = map[string]bool{"small": true}
		p.joined("busy", "small", "other")
		p.takes("busy", "1")
		p.takes("busy", "2")
		p.own["busy"] = 1
		p.speak("busy")
		p.refused("small", "a", "short of memory")
		if p.runEnds("busy", "1") {
			t.Error("a place passes on to a factory for which the machine is short of memory")
		}
		p.low = nil
		p.speak("small")
		if !p.runEnds("busy", "1") {
			t.Fatal("no place passes on after the shortage")
		}
		p.low = map[string]bool{"small": true}
		p.speak("small")
		p.refused("other", "b", "are taken")
		if p.takes("small", "a") {
			t.Error("a turn from before the shortage is used in it")
		}
	})
}

func TestAFactoryWithoutAPlaceIsToldByWhenTheNextOnePasses(t *testing.T) {
	hosttest.OwnFolder(t)
	at := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	const taken = "the places of this machine are taken: it has 2, this factory holds 0 and others hold 2; another factory holds the place, and "
	for name, c := range map[string]struct {
		first, second time.Time
		want          string
	}{
		"both have a limit":   {at.Add(time.Hour), at.Add(32*time.Minute + time.Millisecond), "the next one passes on by 2026-12-31T14:32:01Z at the latest"},
		"one has no limit":    {at.Add(time.Hour), time.Time{}, "the next one passes on by 2026-12-31T15:00:00Z at the latest"},
		"none has a limit":    {time.Time{}, time.Time{}, "no time can be told, because each place has a run without a limit"},
		"one is at its limit": {at.Add(time.Hour), at, "the next one passes on now: its run is at its limit, and the result is being taken"},
		"no run is under way": {},
	} {
		p := newPool(t, map[string]int{"secret-name": 2, "small": 1, "late": 1})
		p.now = at
		p.joined("secret-name", "small", "late")
		p.takes("secret-name", "1")
		p.takes("secret-name", "2")
		p.ends = map[string]map[string]time.Time{"secret-name": {"1": c.first, "2": c.second}}
		if c.want == "" {
			p.ends, c.want = nil, "the time is told when its next run has begun"
		}
		p.speak("secret-name")
		p.May("small", "a", p.now)
		p.May("late", "a", p.now)
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		small, late := p.May("small", "a", p.now), p.May("late", "a", p.now)
		if small != taken+c.want+"; 0 other factories get theirs before" || late != taken+c.want+"; 1 other factory gets one before" {
			t.Errorf("%s: the first in line is told %q, and the next %q", name, small, late)
		}
		if s.Waits["small"]["a"] == "" && s.Waits["late"]["a"] == "" {
			hosttest.Must(t, p.Keep(p.now))
			s, err = factory.ReadSharing()
			hosttest.Must(t, err)
		}
		if s.Waits["small"]["a"] != small {
			t.Errorf("%s: what status reads is %q", name, s.Waits["small"]["a"])
		}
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
