package factory_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAnItemKeepsItsPlaceFromAFactoryThatWaitsWhileTheMachineIsHeldBack(t *testing.T) {
	for name, back := range map[string]map[string]string{
		"for both factories":         {"busy": "it is so", "small": "it is so"},
		"for the one with the place": {"busy": "it is so"},
		"for the one that waits":     {"small": "it is so"},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.OwnFolder(t)
			p := hosttest.NewPool(t, map[string]int{"busy": 1, "small": 1}).Joined("busy", "small")
			turns := func(back map[string]string) {
				t.Helper()
				p.Back = back
				p.Speaks("busy")
				p.Speaks("small")
			}
			if !p.Takes("busy", "1") || p.Takes("small", "a") {
				t.Fatal("the first item does not have the only place")
			}
			turns(back)
			if p.Takes("small", "a") || p.RunEnds("busy", "1") {
				t.Error("the item loses its place while the machine is held back")
			}
			if _, _, why, _ := p.Could("small", p.Now); !strings.Contains(why, "none passes on while the machine is held back") {
				t.Errorf("the factory that waits is told %q", why)
			}
			turns(nil)
			if p.Takes("small", "a") || !p.RunEnds("busy", "1") {
				t.Fatal("no place passes on once the machine is held back no more")
			}
			turns(back)
			if !p.Takes("small", "a") {
				t.Error("with nothing at work no item begins, for a turn from before counts as work")
			}
		})
	}
}

func TestTheFactoriesOfAMachineNeverHoldMoreThanItsPlaces(t *testing.T) {
	hosttest.OwnFolder(t)
	const most, each = 3, 25
	own := map[string]int{"a": most, "b": 2, "c": most, "d": 1}
	p := hosttest.NewPool(t, own).Joined("a", "b", "c", "d")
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
						began, err = p.Begins(root, item, p.Now, func() (bool, error) {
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
					if err := p.Says(root, look(root), p.Now); err != nil {
						t.Error(err)
					}
					mu.Lock()
					at[root], all = slices.DeleteFunc(at[root], func(id string) bool { return id == item }), all-1
					mu.Unlock()
					if err := p.Says(root, look(root), p.Now); err != nil {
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
			if item := fmt.Sprintf("fall-%d", i); p.Count() < most && !p.Takes(root, item) {
				t.Fatalf("%s gets no place for %s", root, item)
			}
		}
	}
	p.Own = map[string]int{"a": 1, "b": 1, "c": 1, "d": 1}
	for root := range p.Own {
		p.Speaks(root)
	}
	highest := most
	for i := range 40 {
		roots := []string{"a", "b", "c", "d"}
		root := roots[i%4]
		p.May(root, "next", p.Now)
		if at := slices.Clone(p.Busy[root]); len(at) != 0 && i%3 != 0 {
			p.RunEnds(root, at[0])
		} else if len(at) != 0 {
			p.Finishes(root, at[0])
		}
		for _, other := range roots {
			if len(p.Busy[other]) == 0 {
				p.Takes(other, fmt.Sprintf("round-%d", i))
			}
		}
		if n := p.Count(); n > highest {
			t.Fatalf("after %d runs %d places are held, and before there were %d", i+1, n, highest)
		} else {
			highest = max(n, 1)
		}
	}
	for root := range p.Own {
		p.Busy[root] = nil
		p.Speaks(root)
	}
	p.Now = p.Now.Add(factory.WishLasts + time.Second)
	if began, err := p.Begins("a", "refused", p.Now, func() (bool, error) { return false, nil }); began || err != nil {
		t.Errorf("what did not begin holds a place: %v", err)
	}
	p.Passes("a", "refused")
	if !p.Takes("b", "one") || p.Takes("c", "two") {
		t.Error("a place that was not used is lost, or was given twice")
	}

	late := hosttest.NewPool(t, map[string]int{"b": 2, "new": 2})
	late.Busy["b"] = []string{"one"}
	hosttest.Must(t, late.Joins([]string{"b", "new"}, late.Now))
	late.Speaks("new")
	late.Refused("new", "three", "not known yet")
	late.Now = late.Now.Add(factory.Unspoken)
	if !late.Takes("new", "three") || late.Takes("new", "four") {
		t.Error("a factory that does not speak keeps the others from their places, or loses the place that it had")
	}
}

func TestAFactoryWithNoPlaceComesFirstAndTheRestGoRoundByTurn(t *testing.T) {
	hosttest.OwnFolder(t)
	p := hosttest.NewPool(t, map[string]int{"busy": 4, "other": 4, "small": 1}).Joined("busy", "other", "small")
	for _, item := range []string{"1", "2", "3", "4"} {
		if !p.Takes("busy", item) {
			t.Fatalf("a place that nobody else wishes for is not given for %s", item)
		}
	}
	p.Refused("busy", "5", "this factory holds 4 and others hold 0")
	p.Refused("other", "1", "it has 4, this factory holds 0 and others hold 4")
	p.Refused("small", "1", "others hold 4")
	p.Finishes("busy", "1")
	p.Refused("busy", "5", "goes to another factory")
	if !p.Takes("other", "1") {
		t.Fatal("a factory with no place does not get the first that is free")
	}
	p.Finishes("busy", "2")
	p.Refused("busy", "5", "goes to another factory")
	p.Refused("other", "2", "goes to another factory")
	if !p.Takes("small", "1") {
		t.Fatal("a second place was given before each has its first")
	}
	for i, root := range []string{"busy", "other", "busy"} {
		waits := map[string]string{"busy": "other", "other": "busy"}[root]
		item := fmt.Sprint(10 + i)
		p.May(root, item, p.Now)
		p.May(waits, item, p.Now)
		p.Finishes("busy", []string{"3", "4", "10"}[i])
		if p.Takes(waits, item) || !p.Takes(root, item) {
			t.Fatalf("place %d does not go to %s", i, root)
		}
	}

	idle := hosttest.NewPool(t, map[string]int{"idle": 1, "ready": 1}).Joined("idle", "ready")
	for range 3 {
		if why := idle.May("idle", "1", idle.Now); why != "" {
			t.Fatal(why)
		}
		idle.Refused("ready", "1", "goes to another factory")
		idle.Now = idle.Now.Add(factory.Untaken / 3)
	}
	idle.May("idle", "1", idle.Now)
	if !idle.Takes("ready", "1") {
		t.Error("a factory that does not use its turn keeps the place from another")
	}
}

func TestTheFileOfTheMachineSetsItsPlacesAndLimits(t *testing.T) {
	file := filepath.Join(hosttest.OwnFolder(t), factory.OwnFile)
	hosttest.Proc(t)
	hosttest.Stat(t, 0, 0)
	busy, all := 0, 0
	var p *hosttest.Pooled
	reads := func(cpu, number, most int) {
		t.Helper()
		p.Now, busy, all = p.Now.Add(factory.Measuring), busy+cpu, all+100
		hosttest.Stat(t, busy, all-busy)
		hosttest.Must(t, p.Measure(p.Now))
		if n, m := p.Has(); n != number || m != most {
			t.Fatalf("the machine has %d of at most %d places, and not %d of %d: %s", n, m, number, most, p.Last.Why)
		}
	}
	own := map[string]int{"a": 2, "b": 5}
	p = hosttest.NewPool(t, own).Joined("a", "b")
	hosttest.Must(t, p.Measure(p.Now))
	reads(100, 5, 5)
	hosttest.Write(t, file, "items = 3\n")
	reads(100, 3, 3)
	for text, want := range map[string]string{"items = 7\ncolour = \"red\"\n": "unknown key colour", "[load]\ncpu = 80\n": "items is missing", "items = 7\n[load]\ncpu = 80\n": "needs down and up"} {
		p.Said = nil
		hosttest.Write(t, file, text)
		reads(100, 3, 3)
		reads(100, 3, 3)
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		if !strings.Contains(s.Fault, want) || len(p.Said) != 1 || !strings.Contains(p.Said[0], want) {
			t.Errorf("of a wrong file it says %q, and status %q", p.Said, s.Fault)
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
	before := p.Now
	for after, want := range map[time.Duration]int{factory.Remembered - time.Minute: 2, factory.Remembered + time.Minute: 1} {
		kept := hosttest.Read(t, filepath.Dir(file), "factories/"+factory.PlacesFile)
		p = hosttest.NewPool(t, own)
		p.Now = before.Add(after)
		p.Joined("a", "b")
		if n, m := p.Has(); n != want || m != 4 {
			t.Errorf("started again after %s it has %d of %d places, and not %d", after, n, m, want)
		}
		hosttest.Write(t, filepath.Join(filepath.Dir(file), "factories", factory.PlacesFile), kept)
	}
	p = hosttest.NewPool(t, own)
	p.Now = before
	p.Joined("a", "b")
	hosttest.Must(t, p.Measure(p.Now))
	reads(0, 2, 4)
	reads(0, 2, 4)
	reads(0, 3, 4)
	hosttest.Must(t, os.Remove(file))
	reads(0, 5, 5)
}

func TestWorkThatRunsKeepsItsPlaceWhenTheNumberFallsOrAnotherWaits(t *testing.T) {
	hosttest.OwnFolder(t)
	p := hosttest.NewPool(t, map[string]int{"busy": 3, "small": 1}).Joined("busy", "small")
	for _, item := range []string{"1", "2", "3"} {
		p.Takes("busy", item)
	}
	p.Own["busy"] = 2
	p.Speaks("busy")
	p.Refused("small", "1", "it has 2, this factory holds 0 and others hold 3")
	holds := func(want ...string) {
		t.Helper()
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		if !slices.Equal(s.Held["busy"], want) {
			t.Errorf("the busy factory holds %v, and not %v", s.Held["busy"], want)
		}
	}
	holds("1", "2", "3")
	if !p.Takes("busy", "2") {
		t.Error("an item that has its place does not go on")
	}
	p.Busy["busy"] = []string{"1", "2", "3"}
	p.Finishes("busy", "1")
	holds("2", "3")
	p.Refused("busy", "4", "are taken")
	if !p.Takes("small", "1") {
		t.Error("the place that was given up does not go to the factory that waits")
	}
	holds("2", "3")
}

func TestTheFirstRunThatEndsGivesItsPlaceToAFactoryThatHoldsNone(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 4\n")
	p := hosttest.NewPool(t, map[string]int{"busy": 4, "one": 1, "two": 1}).Joined("busy", "one", "two")
	p.Looks()
	for _, item := range []string{"1", "2", "3", "4"} {
		if !p.Takes("busy", item) {
			t.Fatalf("there is no place for %s", item)
		}
	}
	p.File.Items = 1
	if p.RunEnds("busy", "1") {
		t.Fatal("a place passes on, and nobody waits for one")
	}
	p.Refused("one", "a", "it has 1, this factory holds 0 and others hold 4")
	p.Refused("two", "a", "it has 1, this factory holds 0 and others hold 4")
	if p.PassesOn("busy", "1", p.Now, func() bool { return true }) {
		t.Error("an item gives up its place while another run of it goes on")
	}
	if !p.RunEnds("busy", "2") {
		t.Fatal("the first run that ends does not give up its place")
	}
	p.HoldsOnly("busy", "1", "3", "4")
	p.Refused("two", "a", "it has 1, this factory holds 0 and others hold 3")
	p.Refused("busy", "2", "it has 1, this factory holds 3 and others hold 0")
	if !p.Takes("one", "a") || p.Takes("one", "b") {
		t.Fatal("the factory that waited the longest gets no place, or more than one")
	}
	if !p.RunEnds("busy", "3") || !p.Takes("two", "a") {
		t.Fatal("the next factory does not get the next place")
	}
	p.HoldsOnly("busy", "1", "4")

	p.May("one", "b", p.Now)
	if p.RunEnds("busy", "1") {
		t.Error("a factory that holds a place gets another one by a turn")
	}
	p.Finishes("one", "a")
	p.Refused("one", "b", "others hold 3")
	p.Finishes("busy", "1")
	p.May("busy", "2", p.Now)
	if !p.Takes("one", "b") {
		t.Error("a factory that gave up its last place gets no turn")
	}

	p.Finishes("one", "b")
	p.Finishes("two", "a")
	p.May("two", "b", p.Now)
	p.Finishes("busy", "4")
	p.HoldsOnly("busy")
	p.Busy["busy"] = nil
	if !p.Takes("busy", "5") {
		t.Fatal("a machine with a free place gives none")
	}
}

func TestATurnAfterALimitRanOutTakesNoMorePlacesThanThatAllows(t *testing.T) {
	hosttest.OwnFolder(t)
	p := hosttest.NewPool(t, map[string]int{"busy": 5, "other": 5, "small": 5})
	p.Full = maps.Clone(p.Own)
	p.Joined("busy", "other", "small")
	if !p.Takes("busy", "1") || !p.Takes("busy", "2") || !p.Takes("other", "1") {
		t.Fatal("the machine does not give three places")
	}
	hosttest.Must(t, p.Lowers("busy", cloud.Fewer{Most: 2, Until: p.Now.Add(45 * time.Minute), For: []cloud.Overran{{Item: "1", Of: "step first", Limit: "45m0s"}}}, p.Now))
	p.Refused("small", "a", "no time can be told, because more places are held than the machine takes now")
	if p.RunEnds("busy", "1") {
		t.Error("a place passes on while more are held than the limit that ran out allows")
	}
	p.Finishes("busy", "1")
	p.Refused("small", "a", "an item of another factory ran out of a limit of 45m0s")
	if !p.RunEnds("busy", "2") {
		t.Fatal("a factory that holds none gets no turn within the number")
	}
	p.Refused("busy", "2", "1 ran out of the limit of 45m0s of step first")
	if !p.Takes("small", "a") || p.Takes("small", "b") {
		t.Error("the factory with the turn gets no place, or more than one")
	}
	if p.Count() != 2 {
		t.Errorf("%d places are held", p.Count())
	}
}

func TestATurnThatIsNotUsedGoesToTheNextFactory(t *testing.T) {
	hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 2\n")
	p := hosttest.NewPool(t, map[string]int{"busy": 2, "one": 1, "two": 1}).Joined("busy", "one", "two")
	p.Looks()
	if !p.Takes("busy", "1") || !p.Takes("busy", "2") {
		t.Fatal("the busy factory does not get both places")
	}
	p.File.Items = 1
	asks := func() (gets []string) {
		for _, root := range []string{"one", "two"} {
			if p.May(root, "a", p.Now) == "" {
				gets = append(gets, root)
			}
		}
		return gets
	}
	asks()
	if !p.RunEnds("busy", "1") {
		t.Fatal("no turn is given")
	}
	first := asks()
	for range 4 {
		p.Now = p.Now.Add(factory.Untaken / 4)
		asks()
	}
	next := asks()
	if len(first) != 1 || len(next) != 1 || first[0] == next[0] {
		t.Fatalf("the turn was that of %v, was not used, and is now that of %v", first, next)
	}
	p.Now = p.Now.Add(factory.WishLasts)
	asks()
	hosttest.Must(t, p.Joins([]string{"new"}, p.Now))
	for range 3 {
		p.Now = p.Now.Add(factory.Untaken / 4)
		if got := asks(); len(got) != 0 {
			t.Fatalf("%v may begin before it is known what still runs", got)
		}
	}
	p.Speaks("new")
	if got := asks(); !slices.Equal(got, next) {
		t.Errorf("%v lost its turn while nothing could begin, and now it is that of %v", next, got)
	}
	if !p.Takes(next[0], "a") || p.Count() != 2 {
		t.Errorf("%v cannot use its turn, and %d places are held", next, p.Count())
	}
}

func TestATurnIsGivenWhicheverLimitHoldsTheMachineBack(t *testing.T) {
	load := map[string]string{"cpu": "cpu = 50", "memory": "memory = 50", "cpu pressure": "pressure.cpu = 50", "memory pressure": "pressure.memory = 50", "io pressure": "pressure.io = 50"}
	for name, limit := range load {
		t.Run(name, func(t *testing.T) {
			hosttest.Write(t, filepath.Join(hosttest.OwnFolder(t), factory.OwnFile), "items = 2\n[load]\n"+limit+"\ndown = \"15s\"\nup = \"1h\"\n")
			hosttest.Proc(t)
			p := hosttest.NewPool(t, map[string]int{"busy": 2, "small": 1}).Joined("busy", "small")
			for i := range 9 {
				hosttest.Stat(t, 100*i, 0)
				hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 2000 kB\nMemFree: 1 kB\nMemAvailable: 20 kB\n")
				for _, of := range []string{"cpu", "memory", "io"} {
					hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", of), "some avg10=90.00 avg60=90.00 avg300=0.00 total=1\n")
				}
				if i == 0 {
					for _, item := range []string{"1", "2"} {
						for range 9 {
							p.Now = p.Now.Add(factory.Measuring)
							hosttest.Must(t, p.Measure(p.Now))
							p.Gauge.Governor.Number = 2
							if p.Takes("busy", item) {
								break
							}
						}
					}
				}
				p.Now = p.Now.Add(factory.Measuring)
				hosttest.Must(t, p.Measure(p.Now))
			}
			short, want := strings.HasPrefix(name, "memory"), 1
			if short {
				want = 2
			}
			if n, _ := p.Has(); n != want || p.Count() != 2 {
				t.Fatalf("the machine has %d places in force, and %d are held", n, p.Count())
			}
			p.Refused("small", "a", fmt.Sprintf("it has %d", want))
			hosttest.Must(t, p.Joins([]string{"new"}, p.Now))
			if p.RunEnds("busy", "1") {
				t.Error("a place passes on while it is not known what still runs")
			}
			p.Speaks("new")
			if short {
				p.Refused("small", "a", "none passes on to this factory while the machine is short of memory")
				if p.RunEnds("busy", "1") {
					t.Error("a place passes on while the machine is short of memory")
				}
				hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 2000 kB\nMemFree: 1900 kB\nMemAvailable: 1900 kB\n")
				hosttest.Write(t, filepath.Join(factory.ProcDir, "pressure", "memory"), "some avg10=0.00 avg60=0.00 avg300=0.00 total=1\n")
				for range 1 + factory.Easing/factory.Measuring {
					p.Now = p.Now.Add(factory.Measuring)
					hosttest.Must(t, p.Measure(p.Now))
				}
				p.Refused("small", "a", "it has 2")
			}
			if !p.RunEnds("busy", "1") || !p.Takes("small", "a") {
				t.Error("no place passes on")
			}
		})
	}
	t.Run("the memory of one factory's own limits", func(t *testing.T) {
		hosttest.OwnFolder(t)
		p := hosttest.NewPool(t, map[string]int{"busy": 2, "small": 1, "other": 1})
		p.Low = map[string]bool{"small": true}
		p.Joined("busy", "small", "other")
		p.Takes("busy", "1")
		p.Takes("busy", "2")
		p.Own["busy"] = 1
		p.Speaks("busy")
		p.Refused("small", "a", "short of memory")
		if p.RunEnds("busy", "1") {
			t.Error("a place passes on to a factory for which the machine is short of memory")
		}
		p.Low = nil
		p.Speaks("small")
		if !p.RunEnds("busy", "1") {
			t.Fatal("no place passes on after the shortage")
		}
		p.Low = map[string]bool{"small": true}
		p.Speaks("small")
		p.Refused("other", "b", "are taken")
		if p.Takes("small", "a") {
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
		p := hosttest.NewPool(t, map[string]int{"secret-name": 2, "small": 1, "late": 1})
		p.Now = at
		p.Joined("secret-name", "small", "late")
		p.Takes("secret-name", "1")
		p.Takes("secret-name", "2")
		p.Ends = map[string]map[string]time.Time{"secret-name": {"1": c.first, "2": c.second}}
		if c.want == "" {
			p.Ends, c.want = nil, "the time is told when its next run has begun"
		}
		p.Speaks("secret-name")
		p.May("small", "a", p.Now)
		p.May("late", "a", p.Now)
		s, err := factory.ReadSharing()
		hosttest.Must(t, err)
		small, late := p.May("small", "a", p.Now), p.May("late", "a", p.Now)
		if small != taken+c.want+"; 0 other factories get theirs before" || late != taken+c.want+"; 1 other factory gets one before" {
			t.Errorf("%s: the first in line is told %q, and the next %q", name, small, late)
		}
		if s.Waits["small"]["a"] == "" && s.Waits["late"]["a"] == "" {
			hosttest.Must(t, p.Keep(p.Now))
			s, err = factory.ReadSharing()
			hosttest.Must(t, err)
		}
		if s.Waits["small"]["a"] != small {
			t.Errorf("%s: what status reads is %q", name, s.Waits["small"]["a"])
		}
	}
}
