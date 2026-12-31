package host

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
)

type pooled struct {
	*places
	t    *testing.T
	now  time.Time
	busy map[string][]string
	own  map[string]int
	said []string
}

func ownFolder(t *testing.T) (folder string) {
	t.Helper()
	folder = t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", folder)
	return filepath.Join(folder, "satelle")
}

func newPool(t *testing.T, own map[string]int) *pooled {
	t.Helper()
	p := &pooled{places: &places{}, t: t, now: time.Now(), busy: map[string][]string{}, own: own}
	p.places.tell = func(what string) { p.said = append(p.said, what) }
	return p
}

func (p *pooled) joined(roots ...string) *pooled {
	p.t.Helper()
	must(p.t, p.joins(roots, p.now))
	for _, root := range roots {
		p.speak(root)
	}
	return p
}

func (p *pooled) speak(root string) {
	p.t.Helper()
	must(p.t, p.says(root, func() atHand { return atHand{busy: p.busy[root], own: p.own[root], most: p.own[root]} }, p.now))
}

func (p *pooled) takes(root, item string) bool {
	p.t.Helper()
	began, err := p.begins(root, item, p.now, func() (bool, error) { p.busy[root] = append(p.busy[root], item); return true, nil })
	must(p.t, err)
	return began
}

func (p *pooled) ends(root, item string) {
	p.t.Helper()
	p.busy[root] = slices.DeleteFunc(p.busy[root], func(id string) bool { return id == item })
	p.speak(root)
}

func (p *pooled) has() (number, most int) {
	p.t.Helper()
	s, err := readSharing()
	must(p.t, err)
	return s.Load.Number, s.Load.Most
}

func (p *pooled) refused(root, item, want string) {
	p.t.Helper()
	if why := p.may(root, item, p.now); why == "" || !strings.Contains(why, want) {
		p.t.Errorf("%s is refused a place for %s with %q, and not %q", root, item, why, want)
	}
}

func TestTheFactoriesOfAMachineNeverHoldMoreThanItsPlaces(t *testing.T) {
	ownFolder(t)
	const most, each = 3, 25
	own := map[string]int{"a": most, "b": 2, "c": most, "d": 1}
	p := newPool(t, own).joined("a", "b", "c", "d")
	var mu sync.Mutex
	at, all, peak := map[string][]string{}, 0, 0
	look := func(root string) func() atHand {
		return func() atHand {
			mu.Lock()
			defer mu.Unlock()
			return atHand{busy: slices.Clone(at[root]), own: own[root], most: own[root]}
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
						began, err = p.begins(root, item, p.now, func() (bool, error) {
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
					if err := p.says(root, look(root), p.now); err != nil {
						t.Error(err)
					}
					mu.Lock()
					at[root], all = slices.DeleteFunc(at[root], func(id string) bool { return id == item }), all-1
					mu.Unlock()
					if err := p.says(root, look(root), p.now); err != nil {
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

	p.own = map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}
	for root := range p.own {
		p.speak(root)
	}
	if began, err := p.begins("a", "refused", p.now, func() (bool, error) { return false, nil }); began || err != nil {
		t.Errorf("what did not begin holds a place: %v", err)
	}
	p.passes("a", "refused")
	if !p.takes("b", "one") || p.takes("c", "two") {
		t.Error("a place that was not used is lost, or was given twice")
	}

	late := newPool(t, map[string]int{"b": 2, "new": 2})
	late.busy["b"] = []string{"one"}
	must(t, late.joins([]string{"b", "new"}, late.now))
	late.speak("new")
	late.refused("new", "three", "not known yet")
	late.now = late.now.Add(unspoken)
	if !late.takes("new", "three") || late.takes("new", "four") {
		t.Error("a factory that does not speak keeps the others from their places, or loses the place that it had")
	}
}

func (w *trial) lentBy(p *places) {
	w.lent = &lent{places: p}
}

func (w *trial) settings() Config {
	w.t.Helper()
	c, err := w.Config(w.t.Context())
	must(w.t, err)
	return c
}

func TestOneReadingOfTheMachineMovesTheNumberOfEveryFactory(t *testing.T) {
	ownFolder(t)
	proc(t)
	one, two := newSmall(t), newSmall(t)
	p := &places{}
	for _, w := range []*trial{one, two} {
		w.stories(3)
		w.parallel("", "")
		w.lentBy(p)
	}
	start := time.Now()
	must(t, p.joins([]string{one.Root, two.Root}, start))
	stat(t, 0, 0)
	throttled := quota(t, "300000 100000")
	throttled(1)
	must(t, one.measure(t.Context(), start))
	must(t, two.measure(t.Context(), start.Add(5*time.Second)))
	for i := 1; i <= 6; i++ {
		at := start.Add(time.Duration(i) * measuring)
		stat(t, 100*i, 0)
		throttled(1 + i)
		must(t, one.measure(t.Context(), at))
		stat(t, 100*i, 100*i)
		must(t, two.measure(t.Context(), at.Add(5*time.Second)))
		a, b := one.kept(), two.kept()
		if !reflect.DeepEqual(a.Measures, b.Measures) || a.Number != b.Number || a.Number != []int{3, 3, 3, 3, 2, 2}[i-1] {
			t.Errorf("after %d readings one factory has %d by %+v, and the other %d by %+v", i, a.Number, a.Measures[0], b.Number, b.Measures[0])
		}
		if !strings.HasSuffix(a.Why, holdsBack(3)) || !strings.HasSuffix(b.Why, holdsBack(3)) {
			t.Errorf("after %d readings a quota is used up, and one factory says %q and the other %q", i, a.Why, b.Why)
		}
	}
	t.Run("and the reason of the machine", func(t *testing.T) {
		write(t, filepath.Join(ownFolder(t), ownFile), "items = 3\n[load]\npressure.cpu = 30\ndown = \"1m\"\nup = \"1m\"\n")
		p := newPool(t, map[string]int{"a": 3}).joined("a")
		for i := range 2 {
			throttled(10 + i)
			must(t, p.measure(p.now.Add(time.Duration(i)*measuring)))
		}
		if !strings.HasPrefix(p.last.Why, "cpu pressure is 90%") || !strings.HasSuffix(p.last.Why, holdsBack(3)) {
			t.Errorf("a quota is used up, and the machine says %q", p.last.Why)
		}
	})
}

func TestTheSharedPlacesOfAMachineRiseOnlyWhenAllAreTaken(t *testing.T) {
	file := filepath.Join(ownFolder(t), ownFile)
	proc(t)
	one, two := newSmall(t), newSmall(t)
	p, now, all := &places{}, time.Now(), 0
	for _, w := range []*trial{one, two} {
		w.stories(-1)
		w.parallel("", "")
	}
	begins := func(lefts map[*trial]int) {
		t.Helper()
		p = &places{}
		for w, left := range lefts {
			w.lentBy(p)
			text, err := json.Marshal(cloud.Load{At: now, Number: left, Most: left, Dynamic: true})
			must(t, err)
			write(t, w.runtime(loadFile), string(text))
			w.recall(now)
		}
		must(t, p.joins([]string{one.Root, two.Root}, now))
	}
	takes := func(w *trial, id string) {
		t.Helper()
		w.count(id, 1)
		if began, err := p.begins(w.Root, id, now, func() (bool, error) { return true, nil }); err != nil || !began {
			t.Fatalf("%s gets no place: %v", id, err)
		}
	}
	speak := func() {
		t.Helper()
		for _, w := range []*trial{one, two} {
			must(t, w.speaks(w.settings(), false, now))
		}
	}
	after := func(when string, rounds, first, second, machine int) {
		t.Helper()
		for range rounds {
			now, all = now.Add(measuring), all+100
			stat(t, 0, all)
			for _, w := range []*trial{one, two} {
				must(t, w.measure(t.Context(), now))
			}
			speak()
			must(t, p.measure(now))
		}
		number, _ := p.number()
		if a, b := one.number(one.settings()), two.number(two.settings()); a != first || b != second || number != machine {
			t.Fatalf("%s the factories have %d and %d and the machine %d, and not %d, %d and %d", when, a, b, number, first, second, machine)
		}
	}
	const up = 2
	begins(map[*trial]int{one: 1, two: 3})
	speak()
	takes(one, "sto_1")
	after("while the first is full and the second idle", 1+up, 2, 3, 3)
	takes(one, "sto_2")
	after("while the first is full again", up, 3, 3, 3)
	after("while a place is free", 3*up, 3, 3, 3)
	takes(two, "sto_1")
	after("with all places taken", up, 4, 4, 4)

	write(t, file, "items = 3\n")
	begins(map[*trial]int{one: 2, two: 1})
	speak()
	after("with places of their own file", 1+4*up, 3, 2, 3)
}

func TestAFactoryWithNoPlaceComesFirstAndTheRestGoRoundByTurn(t *testing.T) {
	ownFolder(t)
	p := newPool(t, map[string]int{"busy": 4, "other": 4, "small": 1}).joined("busy", "other", "small")
	for _, item := range []string{"1", "2", "3", "4"} {
		if !p.takes("busy", item) {
			t.Fatalf("a place that nobody else wishes for is not given for %s", item)
		}
	}
	p.refused("busy", "5", "this factory holds 4 and others hold 0")
	p.refused("other", "1", "it has 4, this factory holds 0 and others hold 4")
	p.refused("small", "1", "others hold 4")
	p.ends("busy", "1")
	p.refused("busy", "5", "goes to another factory")
	if !p.takes("other", "1") {
		t.Fatal("a factory with no place does not get the first that is free")
	}
	p.ends("busy", "2")
	p.refused("busy", "5", "goes to another factory")
	p.refused("other", "2", "goes to another factory")
	if !p.takes("small", "1") {
		t.Fatal("a second place was given before each has its first")
	}
	for i, root := range []string{"busy", "other", "busy"} {
		waits := map[string]string{"busy": "other", "other": "busy"}[root]
		item := fmt.Sprint(10 + i)
		p.may(root, item, p.now)
		p.may(waits, item, p.now)
		p.ends("busy", []string{"3", "4", "10"}[i])
		if p.takes(waits, item) || !p.takes(root, item) {
			t.Fatalf("place %d does not go to %s", i, root)
		}
	}

	idle := newPool(t, map[string]int{"idle": 1, "ready": 1}).joined("idle", "ready")
	for range 3 {
		if why := idle.may("idle", "1", idle.now); why != "" {
			t.Fatal(why)
		}
		idle.refused("ready", "1", "goes to another factory")
		idle.now = idle.now.Add(untaken / 3)
	}
	idle.may("idle", "1", idle.now)
	if !idle.takes("ready", "1") {
		t.Error("a factory that does not use its turn keeps the place from another")
	}
}

func (w *trial) takesIn(p *places, id string, at time.Time) (why string) {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	if why, _ := w.room(w.t.Context(), engine.Action{Item: id, Step: "first"}); why != "" {
		return why
	}
	began, err := p.begins(w.Root, id, at, func() (bool, error) { w.begin(id, worker); return true, nil })
	must(w.t, err)
	if !began {
		return "it has no place"
	}
	return ""
}

func TestAFactoryGetsNoMoreThanItsOwnLimitsAllow(t *testing.T) {
	write(t, filepath.Join(ownFolder(t), ownFile), "items = 9\n")
	proc(t)
	calm, pressed := newSmall(t), newSmall(t)
	calm.apply()
	calm.sets("", "machine_type=dedicated")
	pressed.stories(3)
	pressed.parallel("", "")
	p := &places{}
	start := time.Now()
	must(t, p.joins([]string{calm.Root, pressed.Root}, start))
	for _, w := range []*trial{calm, pressed} {
		w.lentBy(p)
		must(t, w.speaks(w.settings(), false, start))
	}
	for i := range 11 {
		stat(t, 100*i, 0)
		for _, w := range []*trial{calm, pressed} {
			must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
		}
	}
	for _, c := range []struct {
		w    *trial
		id   string
		want string
	}{{pressed, "sto_1", ""}, {pressed, "sto_2", "works on 1 of 1 items"}, {calm, "sto_1", ""}, {calm, "sto_2", ""}, {calm, "sto_3", "works on 2 of 2 items"}} {
		if why := c.w.takesIn(p, c.id, start); !strings.HasSuffix(why, c.want) || (why == "") != (c.want == "") {
			t.Errorf("%s of the factory with %d items: %q, and not %q", c.id, c.w.settings().Machine.Most, why, c.want)
		}
	}
}

func TestTheFileOfTheMachineSetsItsPlacesAndLimits(t *testing.T) {
	file := filepath.Join(ownFolder(t), ownFile)
	proc(t)
	stat(t, 0, 0)
	busy, all := 0, 0
	var p *pooled
	reads := func(cpu, number, most int) {
		t.Helper()
		p.now, busy, all = p.now.Add(measuring), busy+cpu, all+100
		stat(t, busy, all-busy)
		must(t, p.measure(p.now))
		if n, m := p.has(); n != number || m != most {
			t.Fatalf("the machine has %d of at most %d places, and not %d of %d: %s", n, m, number, most, p.last.Why)
		}
	}
	own := map[string]int{"a": 2, "b": 5}
	p = newPool(t, own).joined("a", "b")
	must(t, p.measure(p.now))
	reads(100, 5, 5)
	write(t, file, "items = 3\n")
	reads(100, 3, 3)
	for text, want := range map[string]string{"items = 7\ncolour = \"red\"\n": "unknown key colour", "[load]\ncpu = 80\n": "items is missing", "items = 7\n[load]\ncpu = 80\n": "needs down and up"} {
		p.said = nil
		write(t, file, text)
		reads(100, 3, 3)
		reads(100, 3, 3)
		s, err := readSharing()
		must(t, err)
		if !strings.Contains(s.Fault, want) || len(p.said) != 1 || !strings.Contains(p.said[0], want) {
			t.Errorf("of a wrong file it says %q, and status %q", p.said, s.Fault)
		}
	}
	write(t, file, "items = 4\n[load]\ncpu = 80\ndown = \"15s\"\nup = \"30s\"\n")
	reads(100, 4, 4)
	reads(100, 3, 4)
	reads(100, 3, 4)
	reads(100, 2, 4)
	if p.fault != "" {
		t.Errorf("a file that was mended has the fault %s", p.fault)
	}
	before := p.now
	for after, want := range map[time.Duration]int{remembered - time.Minute: 2, remembered + time.Minute: 1} {
		kept := read(t, filepath.Dir(file), "factories/"+placesFile)
		p = newPool(t, own)
		p.now = before.Add(after)
		p.joined("a", "b")
		if n, m := p.has(); n != want || m != 4 {
			t.Errorf("started again after %s it has %d of %d places, and not %d", after, n, m, want)
		}
		write(t, filepath.Join(filepath.Dir(file), "factories", placesFile), kept)
	}
	p = newPool(t, own)
	p.now = before
	p.joined("a", "b")
	must(t, p.measure(p.now))
	reads(0, 2, 4)
	reads(0, 2, 4)
	reads(0, 3, 4)
	must(t, os.Remove(file))
	reads(0, 5, 5)
}

func TestWorkThatRunsKeepsItsPlaceWhenTheNumberFallsOrAnotherWaits(t *testing.T) {
	ownFolder(t)
	p := newPool(t, map[string]int{"busy": 3, "small": 1}).joined("busy", "small")
	for _, item := range []string{"1", "2", "3"} {
		p.takes("busy", item)
	}
	p.own["busy"] = 2
	p.speak("busy")
	p.refused("small", "1", "it has 2, this factory holds 0 and others hold 3")
	holds := func(want ...string) {
		t.Helper()
		s, err := readSharing()
		must(t, err)
		if !slices.Equal(s.Held["busy"], want) {
			t.Errorf("the busy factory holds %v, and not %v", s.Held["busy"], want)
		}
	}
	holds("1", "2", "3")
	if !p.takes("busy", "2") {
		t.Error("an item that has its place does not go on")
	}
	p.busy["busy"] = []string{"1", "2", "3"}
	p.ends("busy", "1")
	p.refused("small", "1", "are taken")
	holds("2", "3")
	p.ends("busy", "2")
	p.refused("busy", "4", "goes to another factory")
	if !p.takes("small", "1") {
		t.Error("the place that is free does not go to the factory that waits")
	}
	holds("3")
}

func TestWorkThatRanOutOfItsLimitBesideAnotherFactoryLowersTheWholeMachine(t *testing.T) {
	ownFolder(t)
	one, two := newSmall(t), newSmall(t)
	now := time.Now()
	for _, w := range []*trial{one, two} {
		w.stories(-1)
		w.parallel("", "")
		w.leftDynamic(5, nil, now)
		w.recall(now)
	}
	roots := []string{one.Root, two.Root, "fixed"}
	fixed := map[string]bool{}
	begins := func() *places {
		t.Helper()
		p := &places{}
		must(t, p.joins(roots, now))
		for _, w := range []*trial{one, two} {
			w.lentBy(p)
			must(t, w.speaks(w.settings(), false, now))
		}
		must(t, p.says("fixed", func() atHand { return atHand{busy: slices.Collect(maps.Keys(fixed)), own: 2, most: 2} }, now))
		return p
	}
	p := begins()
	takes := func(root, item string) bool {
		t.Helper()
		began, err := p.begins(root, item, now, func() (bool, error) { return true, nil })
		must(t, err)
		return began
	}
	if !takes(one.Root, "sto_1") {
		t.Fatal("the first item gets no place")
	}
	one.count("sto_1", 1)
	a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Step: "verify", Gate: "check"}
	h := one.enter(a, cloud.Lease{})
	ends := one.countsBeside(t.Context(), h, a)
	for _, item := range []string{"sto_2", "sto_5"} {
		if !takes(two.Root, item) {
			t.Fatalf("the other factory gets no place for %s", item)
		}
		two.count(item, 1)
	}
	must(t, one.ranOver(t.Context(), overAt{h, workAt(a), engine.Duration(45 * time.Minute), now}))
	ends()

	const own, others = "sto_1 ran out of the limit of 45m0s of gate check at step verify", "an item of another factory ran out of a limit of 45m0s"
	lowered := func(when string) {
		t.Helper()
		for w, want := range map[*trial]string{one: own, two: others} {
			if n := w.number(w.settings()); n != 2 {
				t.Errorf("%s a factory has the number %d", when, n)
			}
			why, load := p.may(w.Root, "sto_new", now), w.kept().Why
			if !strings.Contains(why, want) || !strings.Contains(load, want) {
				t.Errorf("%s it says %q and %q, and not %q", when, why, load, want)
			}
			if text := why + load; w == two && (strings.Contains(text, "sto_1") || strings.Contains(text, "check") || strings.Contains(text, "verify")) {
				t.Errorf("%s the other factory reads what it was: %s", when, text)
			}
		}
	}
	lowered("after the limit")
	if why := p.may(two.Root, "sto_2", now); why != "" {
		t.Errorf("an item that has its place does not go on: %s", why)
	}
	for _, item := range []string{"sto_3", "sto_4"} {
		if fixed[item] = takes("fixed", item); !fixed[item] {
			t.Errorf("a factory with a number does not get its place for %s", item)
		}
	}
	for _, w := range []*trial{one, two} {
		w.recall(now)
	}
	p = begins()
	lowered("after a restart")

	now = now.Add(45 * time.Minute)
	must(t, p.says("fixed", func() atHand { return atHand{own: 2, most: 2} }, now))
	if why := p.may(two.Root, "sto_new", now); strings.Contains(why, "takes at most") {
		t.Errorf("after the time of the limit it says %q", why)
	}
}

func TestAFactoryAloneOnItsMachineHasTheNumberOfItsOwn(t *testing.T) {
	ownFolder(t)
	proc(t)
	alone, before := newSmall(t), newSmall(t)
	p := &places{}
	start := time.Now()
	for _, w := range []*trial{alone, before} {
		w.stories(3)
		w.parallel("", "")
		must(t, w.learn(t.Context()))
		must(t, w.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, ann))
	}
	must(t, p.joins([]string{alone.Root}, start))
	alone.lentBy(p)
	type seen struct {
		Number, Items, Of int
		Full, Room, Why   string
		Held              bool
	}
	sees := func(w *trial) (s seen) {
		var o offer
		s.Number = w.number(w.settings())
		s.Room, s.Held = w.room(t.Context(), engine.Action{Item: "sto_2", Step: "first"})
		must(t, json.Unmarshal(w.offer(t.Context()), &o))
		s.Items, s.Full = o.Items, o.Full
		if o.Load != nil {
			s.Of, s.Why = o.Load.Number, o.Load.Why
		}
		return s
	}
	busy, numbers := 0, []int{}
	for i, cpu := range slices.Concat([]int{0}, slices.Repeat([]int{100}, 10), slices.Repeat([]int{0}, 10)) {
		busy += cpu
		stat(t, busy, 100*i-busy+100)
		for _, w := range []*trial{alone, before} {
			must(t, w.measure(t.Context(), start.Add(time.Duration(i)*measuring)))
			must(t, w.speaks(w.settings(), false, time.Now()))
		}
		if i == 1 {
			began, err := p.begins(alone.Root, "sto_1", time.Now(), func() (bool, error) { alone.begin("sto_1", worker); return true, nil })
			must(t, err)
			if !began {
				t.Fatal("a factory alone in the service gets no place")
			}
			before.begin("sto_1", worker)
			must(t, alone.speaks(alone.settings(), false, time.Now()))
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
	write(t, filepath.Join(ownFolder(t), ownFile), "items = 2\n")
	w := newSmall(t)
	files := apartFlow(`"left", "right"`)
	files[machinesFile] = "max_stories = 2\n"
	w.put(files)
	w.story("sto_1", "child")
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), ann))
	p := &places{}
	must(t, p.joins([]string{w.Root, "other"}, time.Now()))
	other := func(items ...string) {
		t.Helper()
		must(t, p.says("other", func() atHand { return atHand{busy: items, own: 2, most: 2} }, time.Now()))
	}
	other()
	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	w.lentBy(p)
	speak := func() {
		t.Helper()
		must(t, w.speaks(w.settings(), false, time.Now()))
	}
	speak()
	starts := func(gate string) (engine.Action, bool) {
		t.Helper()
		a := w.gate("sto_1", gate)
		began, err := sh.loop.Starts(a, w.me(), func() (bool, error) { return true, w.Book.Do(a, satelle, w.me()) })
		must(t, err)
		return a, began
	}
	takes := func() bool {
		t.Helper()
		began, err := p.begins("other", "two", time.Now(), func() (bool, error) { return true, nil })
		must(t, err)
		return began
	}
	left, began := starts("left")
	if !began || !takes() {
		t.Fatal("the first gate and the other factory do not get a place each")
	}
	if why, _ := w.room(t.Context(), w.gate("sto_1", "right")); !strings.Contains(why, "the places of this machine are taken") {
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
	must(t, w.Book.Finish(left.Answer(engine.Passed, ""), satelle))
	speak()
	if !takes() {
		t.Error("the place of a gate that ended is not free")
	}
}
