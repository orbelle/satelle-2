package work_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

const (
	swapIsFull = "swap is 60% and the most is 50%"
	diskIsFull = "memory disk /tmp is 85% and the most is 80%"
	loadIsHigh = "load is 13 for each of 4 processors and the most is 2"
)

var strains = map[string]hosttest.Strain{swapIsFull: {Swap: 60}, diskIsFull: {Disk: 85}, loadIsHigh: {Load: 52}}

func disks(t *testing.T) {
	t.Helper()
	hosttest.Proc(t)
	was := factory.FullOf
	factory.FullOf = func(at string) (float64, bool, error) {
		text, err := os.ReadFile(filepath.Join(factory.ProcDir, "full", at))
		if err != nil {
			return 0, false, nil
		}
		percent, err := strconv.ParseFloat(string(text), 64)
		return percent, true, err
	}
	t.Cleanup(func() { factory.FullOf = was })
}

func TestNoFactoryOfABalancedMachineBeginsAnItemBelowThirtyPercentFreeMemory(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	p, now := &factory.Places{}, time.Now()
	both := []*hosttest.Trial{hosttest.NewSmall(t), hosttest.NewSmall(t)}
	hosttest.Must(t, p.Joins([]string{both[0].Root, both[1].Root}, now))
	begin := map[*hosttest.Trial]engine.Action{}
	for _, w := range both {
		w.Stories(3)
		w.Parallel("", "")
		w.LentBy(p)
		w.LeftWith(3, false, now)
		w.Created("sto_1", "sto_2")
		hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
		begin[w] = hosttest.WorkOf("sto_2", "small")["a step"]
	}
	all := func(when string, free float64, want, because string) {
		t.Helper()
		now = now.Add(factory.Measuring)
		for _, w := range both {
			(&hosttest.Member{Trial: w}).Memory(now, free, 0)
			w.GoesAs(when, begin[w], want, because)
		}
	}
	const short = "it is short of memory: free memory is 29.9% and the least is 30%"
	all("at the limit", 30, factory.Worker, "")
	all("below it, while nothing runs", 29.9, "", short)
	if began, err := p.Begins(both[0].Root, "sto_1", now, func() (bool, error) { both[0].Begin("sto_1", factory.Worker); return true, nil }); err != nil || !began {
		t.Fatalf("the first item has no place: %v", err)
	}
	all("below it, while the first factory works", 29.9, "", short)
}

func TestAMachineWithFullSwapOrMemoryDiskTakesNoFurtherItemUntilAMinuteWithinBoth(t *testing.T) {
	for _, most := range []int{3, -1} {
		t.Run(fmt.Sprintf("max_stories %d", most), func(t *testing.T) {
			hosttest.OwnFolder(t)
			disks(t)
			w := hosttest.NewSmall(t)
			w.Stories(most)
			w.Parallel("", "")
			w.Created("sto_1", "sto_2")
			w.Begin("sto_1", factory.Worker)
			now := time.Now()
			w.LeftWith(3, most < 0, now)
			next := hosttest.WorkOf("sto_2", "small")["a step"]
			sees := func(when string, rounds int, s hosttest.Strain, want string) {
				t.Helper()
				for i := range rounds {
					now = now.Add(factory.Measuring)
					if got := w.StrainedBy(now, s); got != want {
						t.Fatalf("%s, at measurement %d, it is held back by %q, and not %q", when, i+1, got, want)
					}
					if want == "" {
						w.GoesAs(when, next, factory.Worker, "")
					} else {
						w.GoesAs(when, next, "", "it is held back: "+want)
					}
					if n := w.Loaded().Number; n != 3 {
						t.Errorf("%s the number is %d", when, n)
					}
				}
			}
			calm := hosttest.Strain{Swap: 50, Disk: 80}
			sees("past the limit of swap at the first measurement", 1, hosttest.Strain{Swap: 60}, swapIsFull)
			sees("past it for longer than a minute", 6, hosttest.Strain{Swap: 60, Disk: 80}, swapIsFull)
			sees("with swap within its limit and the disk past it", 6, hosttest.Strain{Swap: 50, Disk: 85}, diskIsFull)
			sees("within both for 45 seconds", 4, calm, diskIsFull)
			sees("past one anew", 1, hosttest.Strain{Swap: 60}, swapIsFull)
			sees("within both anew", 3, calm, swapIsFull)
			w.Recall(now)
			w.Number(w.ReadConfig())
			w.GoesAs("after a start and before its first measurement", next, "", swapIsFull)
			sees("within both after a start", 4, calm, swapIsFull)
			sees("a minute later", 3, calm, "")
		})
	}
}

func TestAHighLoadHoldsBackOnlyAMachineWhoseLoadDecides(t *testing.T) {
	for _, most := range []int{3, -1} {
		t.Run(fmt.Sprintf("max_stories %d", most), func(t *testing.T) {
			hosttest.OwnFolder(t)
			disks(t)
			w := hosttest.NewSmall(t)
			w.Stories(most)
			w.Parallel("", "")
			w.Created("sto_1", "sto_2")
			w.Begin("sto_1", factory.Worker)
			now := time.Now()
			w.LeftWith(3, most < 0, now)
			next := hosttest.WorkOf("sto_2", "small")["a step"]
			sees := func(load float64, number int, held string) {
				t.Helper()
				now = now.Add(factory.Measuring)
				got := w.StrainedBy(now, hosttest.Strain{Load: load})
				if n := w.Loaded().Number; got != held || n != number {
					t.Fatalf("at a load of %v it takes %d, held back by %q, and not %d by %q", load, n, got, number, held)
				}
				if held == "" {
					w.GoesAs(fmt.Sprintf("at a load of %v", load), next, factory.Worker, "")
				} else {
					w.GoesAs(fmt.Sprintf("at a load of %v", load), next, "", "it is held back: "+held)
				}
			}
			sees(8, 3, "")
			for i := range 5 {
				if most > 0 {
					sees(52, 3, "")
				} else {
					sees(52, []int{3, 3, 3, 3, 2}[i], loadIsHigh)
				}
			}
			sees(8, w.Loaded().Number, "")
		})
	}
}

func TestAMachineHeldBackThatWorksOnNothingBeginsOneItem(t *testing.T) {
	hosttest.OwnFolder(t)
	for why, s := range strains {
		t.Run(why, func(t *testing.T) {
			disks(t)
			now, p := time.Now(), &factory.Places{}
			both := []*hosttest.Trial{hosttest.NewSmall(t), hosttest.NewSmall(t)}
			hosttest.Must(t, p.Joins([]string{both[0].Root, both[1].Root}, now))
			for _, w := range both {
				w.Stories(-1)
				w.Parallel("", "")
				w.LentBy(p)
				w.LeftWith(3, true, now)
				w.Created("sto_1", "sto_2")
				hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
				w.StrainedBy(now, s)
			}
			for _, w := range both {
				w.GoesAs("with nothing at work", hosttest.WorkOf("sto_1", "small")["a step"], factory.Worker, "")
			}
			var began []string
			for _, w := range both {
				hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
			}
			for _, w := range both {
				for _, id := range []string{"sto_1", "sto_2"} {
					got, err := p.Begins(w.Root, id, now, func() (bool, error) { w.Begin(id, factory.Worker); return true, nil })
					hosttest.Must(t, err)
					if got {
						began = append(began, id)
					}
				}
			}
			if len(began) != 1 {
				t.Errorf("two factories that ask at the same moment begin %d items", len(began))
			}
			for _, w := range both {
				w.GoesAs("with one item at work", hosttest.WorkOf("sto_2", "small")["a step"], "", "it is held back: "+why)
			}
			hosttest.Must(t, both[0].Book.Lapse("sto_1", factory.Worker, "it stopped", factory.Satelle))
			for _, w := range both {
				hosttest.Must(t, w.Speaks(w.ReadConfig(), false, now))
			}
			both[1].GoesAs("after it ended", hosttest.WorkOf("sto_2", "small")["a step"], factory.Worker, "")
			hosttest.Must(t, (&hosttest.Member{Trial: both[1]}).TurnsShort(&cloud.Shortage{Measure: factory.FreeMemory, Why: "it is so"}))
			both[1].GoesAs("short of memory too", hosttest.WorkOf("sto_2", "small")["a step"], "", "it is short of memory: it is so")
		})
	}

	w := hosttest.NewSmall(t)
	w.Stories(1)
	w.Parallel("", "")
	w.Created("sto_1", "sto_2")
	w.Begin("sto_1", "host 1")
	there := &cloud.Load{Number: 9, Most: 9, Held: []cloud.Shortage{hosttest.HeldBy("swap")}}
	w.Two(factory.Offer{Items: 9, Load: there})
	w.GoesAs("on another machine with nothing", hosttest.WorkOf("sto_2", "small")["a step"], "host 2", "")
	w.Two(factory.Offer{Items: 9, Load: there, Others: &factory.Besides{Places: 1}})
	w.GoesAs("on another machine where another factory works", hosttest.WorkOf("sto_2", "small")["a step"], "", "m2: it is held back: swap is so")
}

func TestAnItemWithAPlaceGoesOnWhereTheMachineIsHeldBack(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	held := []cloud.Shortage{hosttest.HeldBy("swap"), hosttest.HeldBy("load")}
	for _, who := range []string{"host 1", "host 2"} {
		w := hosttest.NewStepped(t, "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n", factory.MachinesFile, "max_stories = 9\n")
		w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 9\n")
		w.Able.Items = 9
		w.ReadyItems(3)
		knows := func(load *cloud.Load) {
			w.Two(factory.Offer{Items: 9, Load: load})
		}
		knows(nil)
		first := w.Begin("sto_1", who)
		w.Begin("sto_3", map[string]string{"host 1": "host 2", "host 2": "host 1"}[who])
		w.TurnsHeld(held...)
		knows(&cloud.Load{Number: 9, Most: 9, Held: held})
		goesOn := func(when string) {
			t.Helper()
			works := hosttest.WorkOf("sto_1", "small")
			apart := works["a gate"]
			apart.Apart = true
			for what, a := range map[string]engine.Action{"a step": works["a step"], "a gate": works["a gate"], "a gate that runs apart": apart} {
				w.GoesAs(when+", "+what+" of an item with a place", a, who, "")
			}
			w.GoesAs(when+", another item", hosttest.WorkOf("sto_2", "small")["a step"], "", "it is held back: swap is so; load is so")
		}
		goesOn("while its step runs on " + who)
		hosttest.Must(t, w.Book.Finish(first.Answer(engine.Passed, "it is so"), factory.Satelle))
		goesOn("between two steps on " + who)
		if lapsed := w.ItemNow("sto_3").Open[""]; lapsed.Worker == "" {
			t.Errorf("what ran beside it was ended: %+v", w.ItemNow("sto_3"))
		}
	}
}

func TestWorkHandedToAMachineThatIsThenHeldBackIsGivenBackUnlessItsItemHasAPlace(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	for _, shared := range []bool{true, false} {
		w := hosttest.NewSmall(t)
		w.Stories(3)
		w.Parallel("", "")
		w.Created("sto_1", "sto_2")
		w.TurnsHeld()
		if shared {
			p := &factory.Places{}
			hosttest.Must(t, p.Joins([]string{w.Root}, time.Now()))
			w.LentBy(p)
		}
		hosttest.Must(t, w.KeepPlaces(t.Context(), time.Now()))
		w.TurnsHeld(hosttest.HeldBy("swap"))
		handed := func(id string) (string, bool) {
			return w.GetsPlace(t.Context(), w.Begin(id, factory.Worker))
		}
		if why, got := handed("sto_1"); !got {
			t.Errorf("shared %t: the only item is given back: %q", shared, why)
		}
		if why, got := handed("sto_2"); got || why != "it is held back: swap is so" {
			t.Errorf("shared %t: a second item begins: %t, %q", shared, got, why)
		}
		hosttest.Must(t, w.Book.Lapse("sto_2", factory.Worker, "given back", factory.Satelle))
		hosttest.Must(t, w.KeepPlaces(t.Context(), time.Now()))
		if why, got := w.GetsPlace(t.Context(), hosttest.WorkOf("sto_1", "small")["a gate"]); !got {
			t.Errorf("shared %t: the next work of an item with a place is given back: %q", shared, why)
		}
		w.TurnsHeld()
		if why, got := handed("sto_2"); !got {
			t.Errorf("shared %t: held back no more it gives back work: %q", shared, why)
		}
	}
}

func TestNoAgentWithoutAPlaceBeginsBesideOtherWorkWhereRoomIsShort(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.AgentsFile: readers, factory.MachinesFile: "max_stories = 9\n"})
	w.Able.Items = 9
	w.Created("sto_1", "sto_2")
	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{w.Root, "other"}, time.Now()))
	w.LentBy(p)
	other := func(runs bool) {
		t.Helper()
		hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Own: 9, Most: 9, Runs: runs} }, time.Now()))
	}
	other(false)
	hosttest.Must(t, w.Speaks(w.ReadConfig(), false, time.Now()))
	knows := func(there *cloud.Load, others *factory.Besides) {
		w.Two(factory.Offer{Items: 9, Has: []string{factory.AgentOf("coder")}, Load: there, Others: others})
	}
	w.HoldsAll(factory.AgentOf("coder"), factory.RepositoryOf("child"), factory.RemoteOf("child"))
	all := func(when, agents string) {
		t.Helper()
		for what, a := range lightWork("sto_1") {
			a.NoPlace = true
			if work.IsAgents(a) && agents != "" {
				w.GoesAs(when+", "+what, a, "", agents)
			} else {
				w.GoesAs(when+", "+what, a, factory.Worker, "")
			}
		}
	}
	w.TurnsHeld(hosttest.HeldBy("swap"), hosttest.HeldBy("load"))
	const held = "it is held back: swap is so"
	all("with nothing at work", "")
	other(true)
	all("beside another factory", held)
	other(false)
	w.Begin("sto_2", factory.Worker)
	all("beside another item", held)
	w.TurnsHeld(hosttest.HeldBy("load"))
	all("under load alone", "")
	hosttest.Must(t, w.Book.Lapse("sto_2", factory.Worker, "it stopped", factory.Satelle))

	w.TurnsHeld(hosttest.HeldBy("memory disk /tmp"))
	other(true)
	agent := lightWork("sto_1")["a review"]
	agent.NoPlace = true
	if why, got := w.GetsPlace(t.Context(), agent); got || why != "it is held back: memory disk /tmp is so" {
		t.Errorf("handed over beside another factory an agent begins: %t, %q", got, why)
	}
	other(false)
	begins := func(root string) bool {
		t.Helper()
		began, err := p.Alone(root, time.Now(), func() (bool, error) { return true, nil })
		hosttest.Must(t, err)
		return began
	}
	if !begins(w.Root) || begins("other") {
		t.Error("agents of two factories that ask at the same moment do not begin one after the other")
	}

	there := &cloud.Load{Number: 9, Most: 9, Held: []cloud.Shortage{hosttest.HeldBy("swap")}}
	knows(there, &factory.Besides{Runs: true})
	if why := w.HeldFor(w.Role.Known()[1], agent); why != held {
		t.Errorf("on another machine, beside another factory, an agent is held back by %q", why)
	}
	knows(there, nil)
	if why := w.HeldFor(w.Role.Known()[1], agent); why != "" {
		t.Errorf("on another machine with nothing at work an agent is held back by %q", why)
	}
}

func TestStatusNamesWhatHoldsTheMachineBackAtEachItemThatWaits(t *testing.T) {
	hosttest.OwnFolder(t)
	for name, c := range map[string]struct {
		most   int
		config string
	}{"with places": {-1, ""}, "on a full machine": {1, ""}, "at the pace": {-1, "[parallel]\nlimit = 1\n"}} {
		for why, s := range strains {
			if c.most > 0 && s.Load != 0 {
				continue
			}
			t.Run(name+", "+why, func(t *testing.T) {
				disks(t)
				w := hosttest.NewSmall(t)
				w.Stories(c.most)
				w.Parallel("[machine]\n", "[machine]\n"+c.config)
				w.Created("sto_1", "sto_2", "sto_3")
				w.Begin("sto_1", factory.Worker)
				now := time.Now()
				w.LeftWith(3, c.most < 0, now)
				w.StrainedBy(now, s)
				w.CheckPasses()
				hosttest.Must(t, w.NoteCheck())
				held, err := w.Lock()
				hosttest.Must(t, err)
				defer held.Close()
				is, err := w.Status(t.Context())
				hosttest.Must(t, err)
				if is.Machine == nil || !strings.HasPrefix(is.Machine.Takes(), "takes no further item, held back: "+why) {
					t.Errorf("the machine says %+v", is.Machine)
				}
				want := "it is held back: " + why
				if c.config != "" {
					want = "the factory works on 1 of 1 items; " + want
				}
				for _, id := range []string{"sto_2", "sto_3"} {
					if !slices.ContainsFunc(is.Places, func(l factory.Line) bool { return l.Item == id && l.What == want }) {
						t.Errorf("%s waits for %+v and %+v", id, is.Places, is.Waits)
					}
				}
			})
		}
	}
}

func TestAMachineHeldBackByRoomIsOneLimitForTheOrchestratorUntilItIsFree(t *testing.T) {
	disks(t)
	hosttest.Strain{}.Write(t)
	m := hosttest.Alone(t, nil)
	m.ServeNow()
	m.Until("it is measured", func() bool { m.Gauge.Mu.Lock(); defer m.Gauge.Mu.Unlock(); return !m.Gauge.At.IsZero() })
	now := time.Now().Add(time.Hour)
	m.StrainedBy(now, hosttest.Strain{Swap: 60, Load: 52})
	m.Until("the limit is there", func() bool { return len(m.OpenTroubles()) == 1 })
	found := m.OpenTroubles()[0]
	if found.Kind != engine.KindLimit || found.For != engine.ForOrchestrator || !strings.HasSuffix(found.Title, ": held back by swap") || found.Reason != swapIsFull || len(found.Machines) != 1 {
		t.Errorf("the limit is %+v", found)
	}
	m.StrainedBy(now.Add(time.Hour), hosttest.Strain{Swap: 70})
	m.StrainedBy(now.Add(2*time.Hour), hosttest.Strain{})
	m.StrainedBy(now.Add(3*time.Hour), hosttest.Strain{})
	m.Until("the limit is over", func() bool { return len(m.OpenTroubles()) == 0 })
	var did []string
	for _, e := range m.Events0() {
		if strings.HasPrefix(e.Operation, "trouble.") {
			did = append(did, e.Operation)
		}
	}
	if !slices.Equal(did, []string{engine.OpTroubleRaised, engine.OpTroubleEnded}) {
		t.Errorf("the ledger has %q", did)
	}
}

func TestAnItemKeepsItsPlaceFromAFactoryThatWaitsWhileTheMachineIsHeldBack(t *testing.T) {
	for name, back := range map[string]map[string]string{
		"for both factories":         {"busy": "it is so", "small": "it is so"},
		"for the one with the place": {"busy": "it is so"},
		"for the one that waits":     {"small": "it is so"},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.OwnFolder(t)
			p := newPool(t, map[string]int{"busy": 1, "small": 1}).joined("busy", "small")
			turns := func(back map[string]string) {
				t.Helper()
				p.back = back
				p.speak("busy")
				p.speak("small")
			}
			if !p.takes("busy", "1") || p.takes("small", "a") {
				t.Fatal("the first item does not have the only place")
			}
			turns(back)
			if p.takes("small", "a") || p.runEnds("busy", "1") {
				t.Error("the item loses its place while the machine is held back")
			}
			if _, _, why, _ := p.Could("small", p.now); !strings.Contains(why, "none passes on while the machine is held back") {
				t.Errorf("the factory that waits is told %q", why)
			}
			turns(nil)
			if p.takes("small", "a") || !p.runEnds("busy", "1") {
				t.Fatal("no place passes on once the machine is held back no more")
			}
			turns(back)
			if !p.takes("small", "a") {
				t.Error("with nothing at work no item begins, for a turn from before counts as work")
			}
		})
	}
}
