package engine

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func far() *Set {
	return &Set{Source: "one", People: map[string][]string{"ann": {"owner"}, "bo": {}}, Workflows: map[string]Workflow{"small": {Name: "small", Start: "first",
		Steps: map[string]Step{"first": {Command: "pass", Pass: "last"}, "last": {End: true}}}}, Rules: Rules{Default: "small"},
		Remotes: map[string]Remote{"far": {Check: "c", Start: "s", Stop: "e", Key: "K", Most: 2, After: 1, Idle: 1, Life: 2, Silent: 1, Every: 1, Limit: 1, Tries: 2}}}
}

func TestAC2TheBookStartsNoMoreThanMostAlsoWhileOneIsEnding(t *testing.T) {
	w := newWorld(t, far())
	other := w.another("host-2").Book
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			[]*Book{w.book, other}[i%2].StartRemote(fmt.Sprintf("rem_%d", i), "far", "work waits", satelle)
		})
	}
	all.Wait()
	w.must(w.book.Follow())
	open := w.book.f.state.OpenRemotes()
	if len(open) != 2 {
		t.Fatalf("AC2: two books started %d of 2", len(open))
	}
	w.must(w.book.EndRemote(open[0].ID, Ending{Reason: "idle"}, satelle))
	w.refused(w.book.StartRemote("rem_a", "far", "", satelle), "has 2 of 2 machines")
	w.refused(w.book.StartRemote("rem_a", "far", "", owner), "has 2 of 2 machines")
	w.refused(w.book.RemoteEnded(open[1].ID, satelle), "is not being stopped")
	w.must(w.book.RemoteEnded(open[0].ID, satelle))
	w.must(w.book.StartRemote("rem_a", "far", "", owner))
	w.refused(w.book.StartRemote("rem_b", "near", "", owner), "not an applied remote")
}

func TestAC3ManyFailuresInARowEndTheStartsUntilAPersonBeginsAgain(t *testing.T) {
	w := newWorld(t, far())
	fails := func(id string, by Actor) {
		t.Helper()
		w.must(w.book.StartRemote(id, "far", "work waits", by))
		w.must(w.book.EndRemote(id, Ending{Reason: "it never came", Failed: true}, satelle))
		w.must(w.book.RemoteEnded(id, satelle))
	}
	fails("rem_1", satelle)
	fails("rem_2", satelle)
	w.refused(w.book.StartRemote("rem_3", "far", "", satelle), "failed 2 times in a row: it never came")
	fails("rem_3", owner)
	w.must(w.book.StartRemote("rem_4", "far", "", satelle))
	w.must(w.book.EndRemote("rem_4", Ending{Reason: "gone", Failed: true}, satelle))
	w.refused(w.book.StartRemote("rem_5", "far", "", satelle), "failed 2 times in a row: gone")
	w.must(w.book.SwitchRemotes(false, "", owner))
	w.refused(w.book.StartRemote("rem_5", "far", "", owner), "switched off")
	w.refused(w.book.SwitchRemotes(false, "", owner), "switched off already")
	w.must(w.book.SwitchRemotes(true, "", owner))
	w.must(w.book.StartRemote("rem_5", "far", "", satelle))
}

func TestAC5TheTimeAndTheStepARemoteWorkedAreInTheLedger(t *testing.T) {
	w := newWorld(t, far())
	w.must(w.book.StartRemote("rem_1", "far", "work waits", satelle))
	w.must(w.book.JoinRemote("rem_1", "host 7", satelle))
	w.must(w.book.Create("sto_1", Created{Revision: Revision{ID: "r"}}, owner))
	due, err := w.book.Due()
	w.must(err)
	w.pass(time.Hour)
	w.must(w.book.Do(due[0], satelle, "host 7"))
	began := w.now()
	w.refused(w.book.EndRemote("rem_1", Ending{Idle: true}, satelle), "works on sto_1")
	r := w.book.f.state.Remotes["rem_1"]
	if !r.Worked.Equal(began) || r.Did {
		t.Errorf("AC5: %+v", r)
	}
	w.pass(time.Hour)
	w.must(w.book.Finish(due[0].Answer(Passed, ""), satelle))
	w.open("host-3")
	r = w.book.f.state.Remotes["rem_1"]
	if !r.Worked.Equal(w.now()) || !r.Did {
		t.Errorf("AC5: the next book says %+v at %s", r, w.now())
	}
	w.must(w.book.EndRemote("rem_1", Ending{Idle: true}, satelle))
}

func TestAC6OnlyThoseWhoMayStartStopAndSwitch(t *testing.T) {
	set := far()
	w := newWorld(t, set)
	stranger := Actor{Name: "eve", Kind: bystander.Kind, Roles: []string{Orchestrator}}
	w.refused(w.book.StartRemote("rem_1", "far", "", stranger), "eve is not one")
	w.must(w.book.StartRemote("rem_1", "far", "", bystander))
	next := far()
	remote := next.Remotes["far"]
	remote.By = []string{"owner"}
	next.Remotes["far"] = remote
	if _, err := w.book.Apply(next, owner); err != nil {
		t.Fatal(err)
	}
	w.refused(w.book.EndRemote("rem_1", Ending{}, bystander), "by owner, and bo is not one")
	w.refused(w.book.StartRemote("rem_2", "far", "", bystander), "bo is not one")
	w.refused(w.book.SwitchRemotes(false, "", bystander), "bo is not one")
	w.must(w.book.EndRemote("rem_1", Ending{}, owner))
}

func counted(items *int) *Set {
	set := far()
	remote := set.Remotes["far"]
	remote.Most, remote.Items = 3, items
	set.Remotes["far"] = remote
	set.Workflows["small"].Steps["first"] = Step{Command: "pass", Gates: [][]string{{"seen", "asked"}}, Pass: "last"}
	set.Gates = map[string]Gate{"seen": {Command: "pass"}, "asked": {Ask: "pass", Answer: "pass"}}
	return set
}

func (w *world) remoteAs(id, host string) {
	w.t.Helper()
	w.must(w.book.StartRemote(id, "far", "work waits", satelle))
	w.must(w.book.JoinRemote(id, host, satelle))
}

func TestARemoteIsGivenNoMoreThanItsNumberOfItems(t *testing.T) {
	t.Parallel()
	two := 2
	for _, items := range []*int{&two, nil} {
		w := newWorld(t, counted(items))
		over := func(err error) {
			t.Helper()
			if items == nil {
				w.must(err)
			} else {
				w.refused(err, "it was given its number of items, which is 2")
			}
		}
		for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
			w.create(id, Created{Revision: Revision{ID: "r1"}})
		}
		for id, host := range map[string]string{"rem_1": "host 7", "rem_2": "host 8", "rem_3": "host 9"} {
			w.remoteAs(id, host)
		}
		work := w.first(KindCommand, "sto_1")
		w.must(w.book.Do(work, satelle, "host 7"))
		w.passed(work)
		w.must(w.book.Do(w.first(KindCommand, "sto_1"), satelle, "host 7"))
		ask := w.first(KindAsk, "sto_1")
		over(w.book.Do(ask, satelle, "host 7"))
		if items != nil {
			w.must(w.book.Do(ask, satelle, "host 8"))
		}
		w.passed(ask)
		look := w.first(KindCheck, "sto_1")
		w.must(w.book.Looks(look, "host 8", satelle))
		over(w.book.Looks(look, "host 7", satelle))
		w.must(w.book.Looks(look, "host 9", satelle))
		w.must(w.book.Looks(look, "host 9", satelle))
		w.must(w.book.Looks(look, "host 1", satelle))
		w.must(w.book.Do(w.first(KindCommand, "sto_2"), satelle, "host 9"))
		w.must(w.book.Looks(look, "host 9", satelle))
		over(w.book.Do(w.first(KindCommand, "sto_3"), satelle, "host 9"))

		looked := 0
		for _, e := range w.store.events {
			if e.Operation == OpRemoteLooked {
				looked++
			}
		}
		if want := map[bool]int{true: 1, false: 0}[items != nil]; looked != want {
			t.Errorf("%d looks are recorded, and not %d", looked, want)
		}
		if items == nil {
			continue
		}
		w.open("host-2")
		w.refused(w.book.Do(w.first(KindCommand, "sto_3"), satelle, "host 7"), "its number of items")
		w.refused(w.book.Do(w.first(KindCommand, "sto_3"), satelle, "host 9"), "its number of items")
		w.must(w.book.begins(w.first(KindCommand, "sto_3"), satelle, "host 9", Author{}, true))
	}
}

func TestTheLedgerTellsARemoteThatFinishedAPieceFromOneThatOnlyGaveBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t, counted(nil))
	w.remoteAs("rem_1", "host 7")
	w.remoteAs("rem_2", "host 8")
	is := func(id string, gave, lapsed bool) {
		t.Helper()
		if r := w.book.f.state.Remotes[id]; r.Gave != gave || r.Lapsed != lapsed {
			t.Errorf("%+v", r)
		}
	}
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	work := w.first(KindCommand, "sto_1")
	w.must(w.book.Do(work, satelle, "host 7"))
	w.must(w.book.limited(work.result(Report{Limit: &Limit{Until: w.now()}}), satelle))
	is("rem_1", false, false)
	work = w.first(KindCommand, "sto_1")
	w.must(w.book.Do(work, satelle, "host 7"))
	w.must(w.book.Lapse("sto_1", "host 7", "stopped", satelle))
	is("rem_1", false, true)
	work = w.first(KindCommand, "sto_1")
	w.must(w.book.Do(work, satelle, "host 1"))
	w.passed(work)
	seen, ask := w.first(KindCommand, "sto_1"), w.first(KindAsk, "sto_1")
	w.must(w.book.Do(seen, satelle, "host 8"))
	w.must(w.book.Do(ask, satelle, "host 8"))
	w.passed(ask)
	is("rem_2", true, false)
	w.must(w.book.Lapse("sto_1", "host 8", "stopped", satelle))
	is("rem_2", true, true)
}

func farOffInFile(source string, names ...string) *Set {
	set := far()
	set.Source = source
	set.Remotes["near"] = set.Remotes["far"]
	for _, name := range names {
		r := set.Remotes[name]
		r.Off = true
		set.Remotes[name] = r
	}
	return set
}

func TestNobodySwitchesOnARemoteThatItsSettingHasOff(t *testing.T) {
	w := newWorld(t, farOffInFile("one", "far"))
	const fixed = "remotes.far.on is false, and only satelle setting remotes.far.on=true REASON switches it on"
	w.refused(w.book.StartRemote("rem_1", "far", "", satelle), "remote far is off: "+fixed)
	w.refused(w.book.StartRemote("rem_1", "far", "", owner), "remote far is off: "+fixed)
	w.refused(w.book.SwitchRemotes(true, "", owner), "remotes are switched on already: "+fixed)
	w.must(w.book.StartRemote("rem_1", "near", "", satelle))
	w.must(w.book.SwitchRemotes(false, "", owner))
	w.refused(w.book.StartRemote("rem_2", "near", "", owner), "switched off")
	w.must(w.book.SwitchRemotes(true, "", owner))
	w.refused(w.book.StartRemote("rem_2", "far", "", owner), "remote far is off: "+fixed)
	w.must(w.book.StartRemote("rem_2", "near", "", owner))

	w.must(w.book.TakeRunning([]RunningChange{{Key: "remotes.far.on", To: "false"}, {Key: "remotes.far.limit", To: "1"}}, "taken over", satelle))
	w.refused(w.book.StartRemote("rem_3", "far", "", owner), "remote far is off: "+fixed)
	w.must(w.book.SetRunning([]RunningChange{{Key: "remotes.far.on", To: "true"}}, "work waits", fits, owner))
	w.must(w.book.StartRemote("rem_3", "far", "", owner))
	w.refused(w.book.StartRemote("rem_4", "far", "", owner), "has 1 of 1 machines")
	w.refused(w.book.StartRemote("rem_4", "near", "", owner), "remotes.near.limit is not set")
}

func TestTheTimeSinceARemoteIsOffByTheFileOutlastsLaterCommits(t *testing.T) {
	w := newWorld(t, far())
	applies := func(set *Set, by Actor) time.Time {
		t.Helper()
		w.pass(time.Hour)
		if _, err := w.book.Apply(set, by); err != nil {
			t.Fatal(err)
		}
		return w.now()
	}
	since := func(what, by string, at time.Time) {
		t.Helper()
		for _, b := range []*Book{w.book, w.another("host-2").Book} {
			b.View(func(applied Applied, state State) {
				r := applied.RemoteStandings(state)[0]
				if r.Name != "far" || r.On || r.Setting == nil || r.Setting.By != by || !r.Setting.At.Equal(at) {
					t.Errorf("%s: %s, and not by %s at %s", what, r, by, at)
				}
			})
		}
	}
	first := applies(farOffInFile("two", "far"), owner)
	since("switched off", "ann", first)
	applies(farOffInFile("three", "far", "near"), bystander)
	since("a later commit that still has it off", "ann", first)
	applies(farOffInFile("four", "near"), owner)
	again := applies(farOffInFile("five", "far", "near"), bystander)
	since("switched on and off again", "bo", again)
}

func limitedTo(source string, most int) *Set {
	set := far()
	set.Source = source
	r := set.Remotes["far"]
	r.Most, r.Limited = most, true
	set.Remotes["far"] = r
	return set
}

func TestARemoteHasAtMostTheNumberOfItsFileAndFewerByARunningSetting(t *testing.T) {
	t.Parallel()
	w := newWorld(t, limitedTo("one", 2))
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	applies := func(source string, most int) {
		t.Helper()
		if _, err := w.book.Apply(limitedTo(source, most), owner); err != nil {
			t.Fatal(err)
		}
	}
	sets := func(to string) {
		t.Helper()
		w.must(w.book.SetRunning([]RunningChange{{Key: "remotes.far.limit", To: to}}, "why", fits, owner))
	}
	has := func(open, most int, from string) {
		t.Helper()
		w.refused(w.book.StartRemote("rem_more", "far", "", owner), fmt.Sprintf("has %d of %d machines", open, most))
		for _, b := range []*Book{w.book, w.another("host-2").Book} {
			b.View(func(applied Applied, state State) {
				want := fmt.Sprintf("far is on, and has %d of %d machines by %s", open, most, from)
				if got := applied.RemoteStandings(state)[0].String(); got != want {
					t.Errorf("the standing is %q, and not %q", got, want)
				}
			})
		}
	}
	w.must(w.book.StartRemote("rem_1", "far", "", owner))
	w.must(w.book.StartRemote("rem_2", "far", "", owner))
	has(2, 2, "remotes.toml")
	applies("two", 3)
	w.must(w.book.StartRemote("rem_3", "far", "", owner))
	has(3, 3, "remotes.toml")
	sets("1")
	has(3, 1, "a running setting")
	sets("3")
	has(3, 3, "a running setting")
	applies("three", 2)
	has(3, 2, "remotes.toml")
	applies("four", 5)
	has(3, 3, "a running setting")
}
