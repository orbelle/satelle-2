package host

import (
	"encoding/json"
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
	"github.com/orbelle/satelle/v2/ledger"
)

type strain struct{ swap, disk, load float64 }

const (
	swapIsFull = "swap is 60% and the most is 50%"
	diskIsFull = "memory disk /tmp is 85% and the most is 80%"
	loadIsHigh = "load is 13 for each of 4 processors and the most is 2"
)

var strains = map[string]strain{swapIsFull: {swap: 60}, diskIsFull: {disk: 85}, loadIsHigh: {load: 52}}

func disks(t *testing.T) {
	t.Helper()
	proc(t)
	was := fullOf
	fullOf = func(at string) (float64, bool, error) {
		text, err := os.ReadFile(filepath.Join(procDir, "full", at))
		if err != nil {
			return 0, false, nil
		}
		percent, err := strconv.ParseFloat(string(text), 64)
		return percent, true, err
	}
	t.Cleanup(func() { fullOf = was })
}

func (s strain) write(t *testing.T) {
	t.Helper()
	write(t, filepath.Join(procDir, "meminfo"), fmt.Sprintf("MemTotal: 1000 kB\nMemAvailable: 900 kB\nSwapTotal: 1000 kB\nSwapFree: %v kB\n", 1000-10*s.swap))
	write(t, filepath.Join(procDir, "mounts"), "/dev/sda1 / ext4 rw 0 0\ntmpfs /tmp tmpfs rw 0 0\n")
	write(t, filepath.Join(procDir, "full", "tmp"), fmt.Sprint(s.disk))
	write(t, filepath.Join(procDir, "stat"), "cpu  1 1 1 1 1 1 1 1 1 1\ncpu0 1\ncpu1 1\ncpu2 1\ncpu3 1\n")
	write(t, filepath.Join(procDir, "loadavg"), fmt.Sprintf("%v 1.00 1.00 1/100 5\n", s.load))
}

func (w *trial) strainedBy(at time.Time, s strain) (held string) {
	w.t.Helper()
	s.write(w.t)
	must(w.t, w.measure(w.t.Context(), at))
	if l := w.loaded(); l != nil {
		held = l.HeldBy()
	}
	return held
}

func (w *trial) leftWith(number int, dynamic bool, at time.Time) {
	w.t.Helper()
	text, err := json.Marshal(cloud.Load{At: at, Number: number, Most: 9, Dynamic: dynamic, Why: "it is so"})
	must(w.t, err)
	write(w.t, w.runtime(loadFile), string(text))
	w.recall(at)
}

func (w *trial) turnsHeld(held ...cloud.Shortage) {
	w.t.Helper()
	g := &w.gauge
	g.mu.Lock()
	defer g.mu.Unlock()
	now := cloud.Load{Number: 9, Most: 9}
	if g.last != nil {
		now = *g.last
	}
	g.back, g.relaxed, now.Held = held, time.Time{}, held
	must(w.t, w.keepLoad(now))
}

func heldBy(measure string) cloud.Shortage {
	return cloud.Shortage{Measure: measure, Why: measure + " is so", Since: time.Now()}
}

func (w *trial) created(ids ...string) {
	w.t.Helper()
	w.checkPasses()
	for _, id := range ids {
		must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
}

func TestNoFactoryOfABalancedMachineBeginsAnItemBelowThirtyPercentFreeMemory(t *testing.T) {
	ownFolder(t)
	proc(t)
	p, now := &places{}, time.Now()
	both := []*trial{newSmall(t), newSmall(t)}
	must(t, p.joins([]string{both[0].Root, both[1].Root}, now))
	begin := map[*trial]engine.Action{}
	for _, w := range both {
		w.stories(3)
		w.parallel("", "")
		w.lentBy(p)
		w.leftWith(3, false, now)
		w.created("sto_1", "sto_2")
		must(t, w.speaks(w.settings(), false, now))
		begin[w] = workOf("sto_2", "small")["a step"]
	}
	all := func(when string, free float64, want, because string) {
		t.Helper()
		now = now.Add(measuring)
		for _, w := range both {
			(&member{trial: w}).memory(now, free, 0)
			w.goes(when, begin[w], want, because)
		}
	}
	const short = "it is short of memory: free memory is 29.9% and the least is 30%"
	all("at the limit", 30, worker, "")
	all("below it, while nothing runs", 29.9, "", short)
	if began, err := p.begins(both[0].Root, "sto_1", now, func() (bool, error) { both[0].begin("sto_1", worker); return true, nil }); err != nil || !began {
		t.Fatalf("the first item has no place: %v", err)
	}
	all("below it, while the first factory works", 29.9, "", short)
}

func TestAMachineWithFullSwapOrMemoryDiskTakesNoFurtherItemUntilAMinuteWithinBoth(t *testing.T) {
	for _, most := range []int{3, -1} {
		t.Run(fmt.Sprintf("max_stories %d", most), func(t *testing.T) {
			ownFolder(t)
			disks(t)
			w := newSmall(t)
			w.stories(most)
			w.parallel("", "")
			w.created("sto_1", "sto_2")
			w.begin("sto_1", worker)
			now := time.Now()
			w.leftWith(3, most < 0, now)
			next := workOf("sto_2", "small")["a step"]
			sees := func(when string, rounds int, s strain, want string) {
				t.Helper()
				for i := range rounds {
					now = now.Add(measuring)
					if got := w.strainedBy(now, s); got != want {
						t.Fatalf("%s, at measurement %d, it is held back by %q, and not %q", when, i+1, got, want)
					}
					if want == "" {
						w.goes(when, next, worker, "")
					} else {
						w.goes(when, next, "", "it is held back: "+want)
					}
					if n := w.loaded().Number; n != 3 {
						t.Errorf("%s the number is %d", when, n)
					}
				}
			}
			calm := strain{swap: 50, disk: 80}
			sees("past the limit of swap at the first measurement", 1, strain{swap: 60}, swapIsFull)
			sees("past it for longer than a minute", 6, strain{swap: 60, disk: 80}, swapIsFull)
			sees("with swap within its limit and the disk past it", 6, strain{swap: 50, disk: 85}, diskIsFull)
			sees("within both for 45 seconds", 4, calm, diskIsFull)
			sees("past one anew", 1, strain{swap: 60}, swapIsFull)
			sees("within both anew", 3, calm, swapIsFull)
			w.recall(now)
			w.number(w.settings())
			w.goes("after a start and before its first measurement", next, "", swapIsFull)
			sees("within both after a start", 4, calm, swapIsFull)
			sees("a minute later", 3, calm, "")
		})
	}
}

func TestAHighLoadHoldsBackOnlyAMachineWhoseLoadDecides(t *testing.T) {
	for _, most := range []int{3, -1} {
		t.Run(fmt.Sprintf("max_stories %d", most), func(t *testing.T) {
			ownFolder(t)
			disks(t)
			w := newSmall(t)
			w.stories(most)
			w.parallel("", "")
			w.created("sto_1", "sto_2")
			w.begin("sto_1", worker)
			now := time.Now()
			w.leftWith(3, most < 0, now)
			next := workOf("sto_2", "small")["a step"]
			sees := func(load float64, number int, held string) {
				t.Helper()
				now = now.Add(measuring)
				got := w.strainedBy(now, strain{load: load})
				if n := w.loaded().Number; got != held || n != number {
					t.Fatalf("at a load of %v it takes %d, held back by %q, and not %d by %q", load, n, got, number, held)
				}
				if held == "" {
					w.goes(fmt.Sprintf("at a load of %v", load), next, worker, "")
				} else {
					w.goes(fmt.Sprintf("at a load of %v", load), next, "", "it is held back: "+held)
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
			sees(8, w.loaded().Number, "")
		})
	}
}

func TestAMachineHeldBackThatWorksOnNothingBeginsOneItem(t *testing.T) {
	ownFolder(t)
	for why, s := range strains {
		t.Run(why, func(t *testing.T) {
			disks(t)
			now, p := time.Now(), &places{}
			both := []*trial{newSmall(t), newSmall(t)}
			must(t, p.joins([]string{both[0].Root, both[1].Root}, now))
			for _, w := range both {
				w.stories(-1)
				w.parallel("", "")
				w.lentBy(p)
				w.leftWith(3, true, now)
				w.created("sto_1", "sto_2")
				must(t, w.speaks(w.settings(), false, now))
				w.strainedBy(now, s)
			}
			for _, w := range both {
				w.goes("with nothing at work", workOf("sto_1", "small")["a step"], worker, "")
			}
			var began []string
			for _, w := range both {
				must(t, w.speaks(w.settings(), false, now))
			}
			for _, w := range both {
				for _, id := range []string{"sto_1", "sto_2"} {
					got, err := p.begins(w.Root, id, now, func() (bool, error) { w.begin(id, worker); return true, nil })
					must(t, err)
					if got {
						began = append(began, id)
					}
				}
			}
			if len(began) != 1 {
				t.Errorf("two factories that ask at the same moment begin %d items", len(began))
			}
			for _, w := range both {
				w.goes("with one item at work", workOf("sto_2", "small")["a step"], "", "it is held back: "+why)
			}
			must(t, both[0].Book.Lapse("sto_1", worker, "it stopped", satelle))
			for _, w := range both {
				must(t, w.speaks(w.settings(), false, now))
			}
			both[1].goes("after it ended", workOf("sto_2", "small")["a step"], worker, "")
			must(t, (&member{trial: both[1]}).turnsShort(&cloud.Shortage{Measure: freeMemory, Why: "it is so"}))
			both[1].goes("short of memory too", workOf("sto_2", "small")["a step"], "", "it is short of memory: it is so")
		})
	}

	w := newSmall(t)
	w.stories(1)
	w.parallel("", "")
	w.created("sto_1", "sto_2")
	w.begin("sto_1", "host 1")
	there := &cloud.Load{Number: 9, Most: 9, Held: []cloud.Shortage{heldBy("swap")}}
	w.two(offer{Items: 9, Load: there})
	w.goes("on another machine with nothing", workOf("sto_2", "small")["a step"], "host 2", "")
	w.two(offer{Items: 9, Load: there, Others: &besides{Places: 1}})
	w.goes("on another machine where another factory works", workOf("sto_2", "small")["a step"], "", "m2: it is held back: swap is so")
}

func TestAnItemWithAPlaceGoesOnWhereTheMachineIsHeldBack(t *testing.T) {
	ownFolder(t)
	proc(t)
	held := []cloud.Shortage{heldBy("swap"), heldBy("load")}
	for _, who := range []string{"host 1", "host 2"} {
		w := newStepped(t, "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n", machinesFile, "max_stories = 9\n")
		w.parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 9\n")
		w.able.items = 9
		w.readyItems(3)
		knows := func(load *cloud.Load) {
			w.two(offer{Items: 9, Load: load})
		}
		knows(nil)
		first := w.begin("sto_1", who)
		w.begin("sto_3", map[string]string{"host 1": "host 2", "host 2": "host 1"}[who])
		w.turnsHeld(held...)
		knows(&cloud.Load{Number: 9, Most: 9, Held: held})
		goesOn := func(when string) {
			t.Helper()
			works := workOf("sto_1", "small")
			apart := works["a gate"]
			apart.Apart = true
			for what, a := range map[string]engine.Action{"a step": works["a step"], "a gate": works["a gate"], "a gate that runs apart": apart} {
				w.goes(when+", "+what+" of an item with a place", a, who, "")
			}
			w.goes(when+", another item", workOf("sto_2", "small")["a step"], "", "it is held back: swap is so; load is so")
		}
		goesOn("while its step runs on " + who)
		must(t, w.Book.Finish(first.Answer(engine.Passed, "it is so"), satelle))
		goesOn("between two steps on " + who)
		if lapsed := w.itemNow("sto_3").Open[""]; lapsed.Worker == "" {
			t.Errorf("what ran beside it was ended: %+v", w.itemNow("sto_3"))
		}
	}
}

func TestWorkHandedToAMachineThatIsThenHeldBackIsGivenBackUnlessItsItemHasAPlace(t *testing.T) {
	ownFolder(t)
	proc(t)
	for _, shared := range []bool{true, false} {
		w := newSmall(t)
		w.stories(3)
		w.parallel("", "")
		w.created("sto_1", "sto_2")
		w.turnsHeld()
		if shared {
			p := &places{}
			must(t, p.joins([]string{w.Root}, time.Now()))
			w.lentBy(p)
		}
		must(t, w.keepPlaces(t.Context(), time.Now()))
		w.turnsHeld(heldBy("swap"))
		handed := func(id string) (string, bool) {
			return w.getsPlace(t.Context(), w.begin(id, worker))
		}
		if why, got := handed("sto_1"); !got {
			t.Errorf("shared %t: the only item is given back: %q", shared, why)
		}
		if why, got := handed("sto_2"); got || why != "it is held back: swap is so" {
			t.Errorf("shared %t: a second item begins: %t, %q", shared, got, why)
		}
		must(t, w.Book.Lapse("sto_2", worker, "given back", satelle))
		must(t, w.keepPlaces(t.Context(), time.Now()))
		if why, got := w.getsPlace(t.Context(), workOf("sto_1", "small")["a gate"]); !got {
			t.Errorf("shared %t: the next work of an item with a place is given back: %q", shared, why)
		}
		w.turnsHeld()
		if why, got := handed("sto_2"); !got {
			t.Errorf("shared %t: held back no more it gives back work: %q", shared, why)
		}
	}
}

func TestNoAgentWithoutAPlaceBeginsBesideOtherWorkWhereRoomIsShort(t *testing.T) {
	ownFolder(t)
	proc(t)
	w := newSmall(t)
	w.put(map[string]string{agentsFile: readers, machinesFile: "max_stories = 9\n"})
	w.able.items = 9
	w.created("sto_1", "sto_2")
	p := &places{}
	must(t, p.joins([]string{w.Root, "other"}, time.Now()))
	w.lentBy(p)
	other := func(runs bool) {
		t.Helper()
		must(t, p.says("other", func() atHand { return atHand{own: 9, most: 9, runs: runs} }, time.Now()))
	}
	other(false)
	must(t, w.speaks(w.settings(), false, time.Now()))
	knows := func(there *cloud.Load, others *besides) {
		w.two(offer{Items: 9, Has: []string{agentOf("coder")}, Load: there, Others: others})
	}
	w.holdsAll(agentOf("coder"), repositoryOf("child"), remoteOf("child"))
	all := func(when, agents string) {
		t.Helper()
		for what, a := range lightWork("sto_1") {
			a.NoPlace = true
			if isAgents(a) && agents != "" {
				w.goes(when+", "+what, a, "", agents)
			} else {
				w.goes(when+", "+what, a, worker, "")
			}
		}
	}
	w.turnsHeld(heldBy("swap"), heldBy("load"))
	const held = "it is held back: swap is so"
	all("with nothing at work", "")
	other(true)
	all("beside another factory", held)
	other(false)
	w.begin("sto_2", worker)
	all("beside another item", held)
	w.turnsHeld(heldBy("load"))
	all("under load alone", "")
	must(t, w.Book.Lapse("sto_2", worker, "it stopped", satelle))

	w.turnsHeld(heldBy("memory disk /tmp"))
	other(true)
	agent := lightWork("sto_1")["a review"]
	agent.NoPlace = true
	if why, got := w.getsPlace(t.Context(), agent); got || why != "it is held back: memory disk /tmp is so" {
		t.Errorf("handed over beside another factory an agent begins: %t, %q", got, why)
	}
	other(false)
	begins := func(root string) bool {
		t.Helper()
		began, err := p.alone(root, time.Now(), func() (bool, error) { return true, nil })
		must(t, err)
		return began
	}
	if !begins(w.Root) || begins("other") {
		t.Error("agents of two factories that ask at the same moment do not begin one after the other")
	}

	there := &cloud.Load{Number: 9, Most: 9, Held: []cloud.Shortage{heldBy("swap")}}
	knows(there, &besides{Runs: true})
	if why := w.heldFor(w.role.known()[1], agent); why != held {
		t.Errorf("on another machine, beside another factory, an agent is held back by %q", why)
	}
	knows(there, nil)
	if why := w.heldFor(w.role.known()[1], agent); why != "" {
		t.Errorf("on another machine with nothing at work an agent is held back by %q", why)
	}
}

func TestStatusNamesWhatHoldsTheMachineBackAtEachItemThatWaits(t *testing.T) {
	ownFolder(t)
	for name, c := range map[string]struct {
		most   int
		config string
	}{"with places": {-1, ""}, "on a full machine": {1, ""}, "at the pace": {-1, "[parallel]\nlimit = 1\n"}} {
		for why, s := range strains {
			if c.most > 0 && s.load != 0 {
				continue
			}
			t.Run(name+", "+why, func(t *testing.T) {
				disks(t)
				w := newSmall(t)
				w.stories(c.most)
				w.parallel("[machine]\n", "[machine]\n"+c.config)
				w.created("sto_1", "sto_2", "sto_3")
				w.begin("sto_1", worker)
				now := time.Now()
				w.leftWith(3, c.most < 0, now)
				w.strainedBy(now, s)
				w.checkPasses()
				must(t, w.noteCheck())
				held, err := w.lock()
				must(t, err)
				defer held.Close()
				is, err := w.Status(t.Context())
				must(t, err)
				if is.Machine == nil || !strings.HasPrefix(is.Machine.Takes(), "takes no further item, held back: "+why) {
					t.Errorf("the machine says %+v", is.Machine)
				}
				for _, id := range []string{"sto_2", "sto_3"} {
					if !slices.ContainsFunc(is.Places, func(l Line) bool { return l.Item == id && l.What == "it is held back: "+why }) {
						t.Errorf("%s waits for %+v and %+v", id, is.Places, is.Waits)
					}
				}
			})
		}
	}
}

func TestAMachineHeldBackByRoomIsOneLimitForTheOrchestratorUntilItIsFree(t *testing.T) {
	disks(t)
	strain{}.write(t)
	m := alone(t, nil)
	m.serve()
	m.until("it is measured", func() bool { m.gauge.mu.Lock(); defer m.gauge.mu.Unlock(); return !m.gauge.at.IsZero() })
	now := time.Now().Add(time.Hour)
	m.strainedBy(now, strain{swap: 60, load: 52})
	m.until("the limit is there", func() bool { return len(m.openTroubles()) == 1 })
	found := m.openTroubles()[0]
	if found.Kind != engine.KindLimit || found.For != engine.ForOrchestrator || !strings.HasSuffix(found.Title, ": held back by swap") || found.Reason != swapIsFull || len(found.Machines) != 1 {
		t.Errorf("the limit is %+v", found)
	}
	m.strainedBy(now.Add(time.Hour), strain{swap: 70})
	m.strainedBy(now.Add(2*time.Hour), strain{})
	m.strainedBy(now.Add(3*time.Hour), strain{})
	m.until("the limit is over", func() bool { return len(m.openTroubles()) == 0 })
	var did []string
	for _, e := range m.events0() {
		if strings.HasPrefix(e.Operation, "trouble.") {
			did = append(did, e.Operation)
		}
	}
	if !slices.Equal(did, []string{engine.OpTroubleRaised, engine.OpTroubleEnded}) {
		t.Errorf("the ledger has %q", did)
	}
}

func TestAMachineHeldBackByRoomThatTakesNothingNewIsNoLimitOnceItsEarlierWorkEnded(t *testing.T) {
	w := newSmall(t)
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nlimit = \"1h\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.seen]\ncommand = \"small\"\n" + onlyRule,
		"workflows/tidy.toml":  strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
	})
	w.created("sto_2")
	w.withRevision("sto_1")
	w.joinedBy(map[string]offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{heldBy(cloud.MeasureSwap)}}}})
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
	}))
	own, err := w.StartSchedule("tidy", "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	w.allSent()
	w.able.looked = true
	limits := func(when string, want ...string) {
		t.Helper()
		w.troubles.last = time.Time{}
		must(t, w.noteTroubles(t.Context(), w.role.known()))
		var titles []string
		for _, o := range w.openTroubles() {
			if strings.Contains(o.Title, "held back") {
				titles = append(titles, o.Title)
			}
		}
		if !slices.Equal(titles, want) {
			t.Errorf("%s the limits are %q, and not %q", when, titles, want)
		}
	}
	const bySwap = "m2: held back by swap"
	before := time.Now()
	w.begin("sto_2", "host 1")
	step := w.begin("sto_1", "host 2")
	limits("while it takes work", bySwap)
	w.sets("attic", "max_stories=0")
	limits("while a step from before runs", bySwap)
	must(t, w.Book.Away(before, satelle))
	limits("after a time without a prime, while that step runs,", bySwap)
	task := w.begin(own[1], "host 2")
	must(t, w.Book.Finish(step.Answer(engine.Passed, ""), satelle))
	limits("while only its scheduled task from later and a step of another machine run")
	w.sets("attic", "max_stories=")
	limits("when it takes work again", bySwap)
	must(t, w.Book.Finish(task.Answer(engine.Passed, ""), satelle))
	gate := w.beginGate("sto_1", "seen", "host 2")
	w.sets("attic", "max_stories=0")
	limits("while a gate from before runs", bySwap)
	must(t, w.Book.Finish(gate.Answer(engine.Passed, ""), satelle))
	limits("when that gate has ended")
}

func TestAnItemKeepsItsPlaceFromAFactoryThatWaitsWhileTheMachineIsHeldBack(t *testing.T) {
	for name, back := range map[string]map[string]string{
		"for both factories":         {"busy": "it is so", "small": "it is so"},
		"for the one with the place": {"busy": "it is so"},
		"for the one that waits":     {"small": "it is so"},
	} {
		t.Run(name, func(t *testing.T) {
			ownFolder(t)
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
			if _, _, why, _ := p.could("small", p.now); !strings.Contains(why, "none passes on while the machine is held back") {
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
