package engine

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func far() *Set {
	return &Set{Source: "one", People: map[string][]string{"ann": {"owner"}, "bo": {}}, Workflows: map[string]Workflow{"small": {Name: "small", Start: "first",
		Steps: map[string]Step{"first": {Command: "pass", Pass: "last"}, "last": {End: true}}}}, Rules: Rules{Default: "small"}}
}

func fits(Running) error { return nil }

func TestARunningSettingOfAMachineGoesBeforeThatOfTheFactoryAndIsTakenBack(t *testing.T) {
	w := newWorld(t, far())
	const key = "max_stories"
	holds := func(machine, want, by, reason string, at time.Time) {
		t.Helper()
		for _, b := range []*Book{w.book, w.another("host-2").Book} {
			b.View(func(applied Applied, _ State) {
				v, _ := applied.Running.Of(key, machine)
				if v.Value != want || v.By != by || v.Reason != reason || !v.At.Equal(at) {
					t.Errorf("on %q it is %+v, and not %s by %s at %s: %s", machine, v, want, by, at, reason)
				}
			})
		}
	}
	set := func(machine, to, reason string) time.Time {
		t.Helper()
		w.pass(time.Hour)
		w.must(w.book.SetRunning([]RunningChange{{Key: key, Machine: machine, To: to}}, reason, fits, owner))
		return w.now()
	}
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "2"}}, "early", fits, owner), "not taken over yet")
	began := w.now()
	w.must(w.book.TakeRunning([]RunningChange{{Key: key, To: "12"}}, "from a file", satelle))
	w.must(w.book.TakeRunning([]RunningChange{{Key: key, To: "99"}}, "from a file again", satelle))
	holds("nut", "12", "satelle", "from a file", began)

	own := set("nut", "4", "it is hot")
	holds("nut", "4", "ann", "it is hot", own)
	holds("home", "12", "satelle", "from a file", began)
	all := set("", "8", "it is late")
	holds("nut", "4", "ann", "it is hot", own)
	holds("home", "8", "ann", "it is late", all)

	w.refused(w.book.SetRunning([]RunningChange{{Key: key, Machine: "nut", To: "4"}}, "again", fits, owner), "max_stories on nut is 4 already")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, Machine: "home"}}, "why", fits, owner), "max_stories on home is not set")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}, {Key: key, To: "6"}}, "why", fits, owner), "named twice")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}}, " ", fits, owner), "needs a reason")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}}, "why", func(r Running) error {
		v, _ := r.Of(key, "home")
		return refuse("home would have %s", v.Value)
	}, owner), "home would have 5")
	set("nut", "", "it is cool")
	holds("nut", "8", "ann", "it is late", all)

	events, err := w.book.store.Read(0)
	w.must(err)
	var last runningEvent
	e := events[len(events)-1]
	w.must(with(e, func(v runningEvent) { last = v }))
	if len(last.Changes) != 1 || last.Changes[0] != (RunningChange{Key: key, Machine: "nut", From: "4"}) || last.Reason != "it is cool" || e.Actor != "ann" || e.Operation != OpRunningSet {
		t.Errorf("the ledger holds %+v", e)
	}
}

func TestAnApplyEndsOnlyTheSettingWhoseOwnKeyItChanges(t *testing.T) {
	t.Parallel()
	writes := func(source, key, machine, value string) *Set {
		set := far()
		set.Source = source
		set.MaxStories, set.HeavyGates, set.MachineTypes = map[string]int{"barn": 7}, map[string]int{"barn": 7}, map[string]string{"barn": Balanced}
		switch n, _ := strconv.Atoi(value); {
		case value == "":
		case key == RunningMax:
			set.MaxStories[machine] = n
		case key == RunningHeavy:
			set.HeavyGates[machine] = n
		default:
			set.MachineTypes[machine] = value
		}
		return set
	}
	for key, value := range map[string]struct{ first, second, set string }{
		RunningMax:   {"6", "5", "1"},
		RunningHeavy: {"1", "2", "3"},
		RunningType:  {Dedicated, Server, Balanced},
	} {
		for _, machine := range []string{"", "nut"} {
			for how, file := range map[string][2]string{"added": {"", value.first}, "changed": {value.first, value.second}, "taken out": {value.second, ""}} {
				t.Run(key+" on "+strconv.Quote(machine)+" "+how, func(t *testing.T) {
					w := newWorld(t, writes("one", key, machine, file[0]))
					w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
					for _, of := range []string{"", "nut", "home"} {
						w.pass(time.Hour)
						w.must(w.book.SetRunning([]RunningChange{{Key: RunningMax, Machine: of, To: "1"}, {Key: RunningHeavy, Machine: of, To: "3"}, {Key: RunningType, Machine: of, To: Balanced}}, "for "+strconv.Quote(of), fits, owner))
					}
					applied, _ := w.fold()
					want := slices.DeleteFunc(applied.Running.All(), func(v RunningValue) bool { return v.Key == key && v.Machine == machine })
					w.pass(time.Hour)
					_, err := w.book.Apply(writes("two", key, machine, file[1]), owner)
					w.must(err)
					applied, _ = w.fold()
					if got := applied.Running.All(); len(got) != 8 || !slices.Equal(got, want) {
						t.Errorf("these stay:\n%+v, and not\n%+v", got, want)
					}
					events, err := w.book.store.Read(0)
					w.must(err)
					last := events[len(events)-1]
					if last.Operation != OpRunningSet {
						t.Fatalf("the ledger ends with %+v", last)
					}
					w.must(with(last, func(v runningEvent) {
						if !slices.Equal(v.Changes, []RunningChange{{Key: key, Machine: machine, From: value.set}}) || v.Reason != "commit two changes machines.toml" {
							t.Errorf("the ledger says that these ended: %+v", v)
						}
					}))
				})
			}
		}
	}
}

func TestOnlyWhoMayAnswerForTheFactoryOrTheOrchestratorChangesARunningSetting(t *testing.T) {
	set := far()
	set.Roles = map[string][]string{"admin": {RightAnswer, RightManage}, "maker": {RightAsk, RightChange}}
	set.People = map[string][]string{"ann": {"admin"}, "bo": {"maker"}}
	w := newWorld(t, set)
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	changes := []RunningChange{{Key: "max_stories", To: "2"}}
	w.refused(w.book.SetRunning(changes, "why", fits, bystander), "this needs the right answer")
	for _, by := range []Actor{{Name: "coder", Kind: ledger.KindAgent}, Client("Claude for ann", "ann")} {
		w.refused(w.book.SetRunning(changes, "why", fits, by), "which only a person has")
	}
	w.must(w.book.SetRunning(changes, "why", fits, owner))
	if got := roleOf(t, w.store); got != "admin" {
		t.Errorf("ann changes it as %q", got)
	}
	w.must(w.book.SetRunning([]RunningChange{{Key: "max_stories", To: "3"}}, "why", fits, orchestrator))
	if got := roleOf(t, w.store); got != Orchestrator {
		t.Errorf("the orchestrator changes it as %q", got)
	}
}

func TestOnlyWhoMayChangeARunningSettingSaysThatItsEndWasSeen(t *testing.T) {
	t.Parallel()
	writes := func(source string, most int) *Set {
		set := far()
		set.Source, set.MaxStories = source, map[string]int{"": most}
		set.Roles = map[string][]string{"admin": {RightAnswer, RightManage, RightChange}, "maker": {RightAsk, RightChange}}
		set.People = map[string][]string{"ann": {"admin"}, "bo": {"maker"}}
		return set
	}
	w := newWorld(t, writes("one", 9))
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	for most, source := range []string{"two", "three"} {
		w.must(w.book.SetRunning([]RunningChange{{Key: RunningMax, To: "1"}}, "it is hot", fits, owner))
		_, err := w.book.Apply(writes(source, most+5), owner)
		w.must(err)
	}
	ended := func() []EndedSettings { _, state := w.fold(); return state.Ended() }
	all := ended()
	if len(all) != 2 || all[0].Commit != "two" || all[1].Commit != "three" {
		t.Fatalf("these wait to be seen: %+v", all)
	}
	n := len(w.store.events)
	for _, c := range []struct {
		by   Actor
		want string
	}{
		{bystander, "this needs the right answer"},
		{Actor{Name: "coder", Kind: ledger.KindAgent}, "which only a person has"},
		{Client("Claude for ann", "ann"), "which only a person has"},
	} {
		w.refused(w.book.SawPast(all[0].Event, c.by), c.want)
	}
	if len(w.store.events) != n {
		t.Fatal("what is refused was recorded")
	}
	for i, c := range []struct {
		by   Actor
		role string
	}{{owner, "admin"}, {orchestrator, Orchestrator}} {
		w.must(w.book.SawPast(all[i].Event, c.by))
		if got := roleOf(t, w.store); got != c.role {
			t.Errorf("%s saw it as %q", c.by.Name, got)
		}
		w.refused(w.book.SawPast(all[i].Event, c.by), "is nothing that waits to be seen")
		if left := ended(); len(left) != 1-i {
			t.Errorf("after %s saw one, these wait: %+v", c.by.Name, left)
		}
	}
}

func TestTheSettingOfAMachineMovesWithinTheNumberOfItsFile(t *testing.T) {
	t.Parallel()
	type file = map[string]int
	for _, c := range []struct {
		file      file
		own, all  string
		limit     string
		max, upTo int
		most      int
	}{
		{nil, "", "", "", -1, 0, 0},
		{nil, "", "", "5", -1, 0, 5},
		{nil, "7", "2", "", 7, 0, 7},
		{nil, "7", "2", "5", 7, 0, 5},
		{nil, "-1", "2", "", -1, 0, 0},
		{file{"": 4}, "", "", "", 4, 0, 4},
		{file{"": 4}, "3", "", "", 3, 0, 3},
		{file{"": 4}, "4", "", "", 4, 0, 4},
		{file{"": 4}, "6", "", "", 4, 0, 4},
		{file{"": 4}, "-1", "", "", -1, 4, 4},
		{file{"": 4}, "", "-1", "3", -1, 4, 3},
		{file{"": 8, "nut": 4}, "", "6", "", 4, 0, 4},
		{file{"": 8, "nut": 4}, "", "2", "", 2, 0, 2},
		{file{"": 4, "nut": 9}, "8", "", "", 8, 0, 8},
		{file{"": 4, "nut": -1}, "8", "", "", 8, 0, 8},
		{file{"": 4, "nut": -1}, "", "", "", -1, 0, 0},
		{file{"home": 2}, "", "", "", -1, 0, 0},
		{nil, "0", "2", "", 0, 0, 0},
		{file{"": 4, "nut": 9}, "0", "", "", 0, 0, 0},
		{file{"": 4}, "0", "3", "5", 0, 0, 0},
	} {
		r := Running{Written: c.file}.With([]RunningChange{{Key: RunningMax, Machine: "nut", To: c.own}, {Key: RunningMax, To: c.all}, {Key: RunningLimit, To: c.limit}}, "ann", time.Now(), "why")
		if max, upTo := r.Stories("nut", 0); max != c.max || upTo != c.upTo || r.Most("nut", 0) != c.most {
			t.Errorf("%+v gives %d up to %d, and at most %d", c, max, upTo, r.Most("nut", 0))
		}
	}
}

func TestTheMaxStoriesOfAMachineComeFromTheSettingThenTheFileThenWhatItSaid(t *testing.T) {
	t.Parallel()
	type file = map[string]int
	for _, c := range []struct {
		own, all  string
		file      file
		said      int
		limit     string
		max, upTo int
		most      int
	}{
		{"", "", nil, 1, "", 1, 0, 1},
		{"", "", nil, -1, "", -1, 0, 0},
		{"", "", nil, 0, "", -1, 0, 0},
		{"", "", nil, -5, "", -1, 0, 0},
		{"", "", nil, 6, "4", 6, 0, 4},
		{"", "", file{"nut": 2}, 1, "", 2, 0, 2},
		{"", "", file{"nut": 2, "": 5}, 3, "", 2, 0, 2},
		{"", "", file{"": 4}, 1, "", 4, 0, 4},
		{"", "", file{"": 4}, 6, "", 4, 0, 4},
		{"", "", file{"": -1}, 1, "", -1, 0, 0},
		{"", "", file{"nut": -1}, 1, "", -1, 0, 0},
		{"", "", file{"home": 4}, 1, "", 1, 0, 1},
		{"3", "", nil, 1, "", 3, 0, 3},
		{"1", "", nil, 3, "", 1, 0, 1},
		{"-1", "", nil, 1, "", -1, 0, 0},
		{"", "3", nil, 1, "", 3, 0, 3},
		{"", "1", nil, 3, "", 1, 0, 1},
		{"", "-1", nil, 1, "", -1, 0, 0},
		{"-1", "", file{"": 4}, 1, "", -1, 4, 4},
	} {
		r := Running{Written: c.file}.With([]RunningChange{{Key: RunningMax, Machine: "nut", To: c.own}, {Key: RunningMax, To: c.all}, {Key: RunningLimit, To: c.limit}}, "ann", time.Now(), "why")
		if max, upTo := r.Stories("nut", c.said); max != c.max || upTo != c.upTo || r.Most("nut", c.said) != c.most {
			t.Errorf("%+v gives %d up to %d, and at most %d", c, max, upTo, r.Most("nut", c.said))
		}
	}
}

func TestMaxStoriesAboveTheNumberOfTheFileIsRefused(t *testing.T) {
	t.Parallel()
	set := far()
	set.MaxStories = map[string]int{"": 6, "nut": 4}
	w := newWorld(t, set)
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	to := func(machine, value string) error {
		return w.book.SetRunning([]RunningChange{{Key: RunningMax, Machine: machine, To: value}}, "why", fits, owner)
	}
	before, _ := w.book.Head()
	w.refused(to("nut", "6"), "max_stories on nut cannot be 6: the most is 4, the number in machines.toml")
	w.refused(to("home", "7"), "max_stories on home cannot be 7: the most is 6, the number in machines.toml")
	w.refused(to("", "7"), "max_stories cannot be 7: the most is 6, the number in machines.toml")
	if after, _ := w.book.Head(); after != before {
		t.Error("it is refused, and the ledger has a new event")
	}
	for _, value := range []string{"-1", "4", "3", ""} {
		w.must(to("nut", value))
	}
	w.must(to("", "6"))
}

func TestTheNumberOfHeavyGatesComesFromTheSettingThenTheFileAndMayBeAboveIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		file     map[string]int
		own, all string
		most     int
	}{
		{nil, "", "", 0},
		{map[string]int{"home": 2}, "", "", 0},
		{map[string]int{"": 2}, "", "", 2},
		{map[string]int{"": 2, "nut": 1}, "", "", 1},
		{map[string]int{"": 2, "nut": 1}, "", "3", 3},
		{map[string]int{"": 2, "nut": 1}, "4", "3", 4},
		{nil, "", "3", 3},
	} {
		set := far()
		set.HeavyGates = c.file
		w := newWorld(t, set)
		w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
		for machine, value := range map[string]string{"nut": c.own, "": c.all} {
			if value != "" {
				w.must(w.book.SetRunning([]RunningChange{{Key: RunningHeavy, Machine: machine, To: value}}, "why", fits, owner))
			}
		}
		applied, _ := w.fold()
		if most, _, _ := applied.Runs().HeavyGates("nut"); most != c.most {
			t.Errorf("%+v gives %d", c, most)
		}
	}
}

func TestZeroStoriesAreForOneMachineAndNotForAll(t *testing.T) {
	t.Parallel()
	for machine, says := range map[string]string{"": "-1 or a whole number of at least 1", "nut": "-1, 0 for nothing new, or a whole number of at least 1"} {
		for value, good := range map[string]bool{"0": machine != "", "-1": true, "1": true, "-2": false, "1.5": false} {
			got, err := PlainRunning([]RunningChange{{Key: RunningMax, To: value}}, machine)
			if !good {
				if want := `max_stories cannot be "` + value + `": it is ` + says; err == nil || err.Error() != want {
					t.Errorf("%q on %q: %v", value, machine, err)
				}
				continue
			}
			if err != nil || got[0] != (RunningChange{Key: RunningMax, Machine: machine, To: value}) {
				t.Errorf("%q on %q gives %+v: %v", value, machine, got, err)
			}
			r := Running{}.With(got, "ann", time.Now(), "why")
			if r.TakesNothing("nut") != (value == "0") || r.TakesNothing("home") {
				t.Errorf("with %q on %q nut takes nothing: %t, and home: %t", value, machine, r.TakesNothing("nut"), r.TakesNothing("home"))
			}
		}
	}
}

func TestAMachineTypeIsServerOrBalancedAndNothingElse(t *testing.T) {
	t.Parallel()
	for _, machine := range []string{"", "nut"} {
		for value, good := range map[string]bool{"server": true, "dedicated": true, "balanced": true, "": true, "off": false, "Server": false, "Dedicated": false, "dedicate": false, "1": false} {
			got, err := PlainRunning([]RunningChange{{Key: "machine_type", To: value}}, machine)
			if !good {
				if want := `machine_type cannot be "` + value + `": it is server or balanced`; err == nil || err.Error() != want {
					t.Errorf("%q on %q: %v", value, machine, err)
				}
			} else if err != nil || got[0] != (RunningChange{Key: "machine_type", Machine: machine, To: value}) {
				t.Errorf("%q on %q gives %+v: %v", value, machine, got, err)
			}
		}
	}
}

func TestTheTypeOfAMachineComesFromTheSettingThenTheFileThenWhatItSaid(t *testing.T) {
	t.Parallel()
	type file = map[string]string
	for _, c := range []struct {
		own, all string
		file     file
		said     string
		want     string
		from     string
	}{
		{"dedicated", "balanced", file{"nut": "balanced"}, "balanced", "server", FromARunning},
		{"server", "balanced", file{"nut": "balanced"}, "balanced", "server", FromARunning},
		{"balanced", "dedicated", file{"nut": "dedicated"}, "dedicated", "balanced", FromARunning},
		{"", "dedicated", file{"nut": "balanced"}, "balanced", "server", FromARunning},
		{"", "", file{"nut": "dedicated", "": "balanced"}, "balanced", "server", MachinesFile},
		{"", "", file{"nut": "server", "": "balanced"}, "balanced", "server", MachinesFile},
		{"", "", file{"nut": "balanced", "": "dedicated"}, "dedicated", "balanced", MachinesFile},
		{"", "", file{"home": "balanced", "": "dedicated"}, "balanced", "server", MachinesFile},
		{"", "", file{"": "balanced"}, "dedicated", "balanced", MachinesFile},
		{"", "", file{"home": "balanced"}, "dedicated", "server", FromAMachine},
		{"", "", nil, "server", "server", FromAMachine},
		{"", "", nil, "off", "balanced", FromAMachine},
		{"", "", nil, "fast", "balanced", ""},
		{"", "", nil, "", "balanced", ""},
	} {
		r := Running{Types: c.file}.With([]RunningChange{{Key: RunningType, Machine: "nut", To: c.own}, {Key: RunningType, To: c.all}}, "ann", time.Now(), "why")
		if value, from := r.Type("nut", c.said); value != c.want || from != c.from {
			t.Errorf("%+v gives %s from %q", c, value, from)
		}
	}
}
