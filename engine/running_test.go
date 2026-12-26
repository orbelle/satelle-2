package engine

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func fits(Running) error { return nil }

func TestARunningSettingOfAMachineGoesBeforeThatOfTheFactoryAndIsTakenBack(t *testing.T) {
	w := newWorld(t, far())
	const key = "machine.items"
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
	holds("nuc", "12", "satelle", "from a file", began)

	own := set("nuc", "4", "it is hot")
	holds("nuc", "4", "ann", "it is hot", own)
	holds("home", "12", "satelle", "from a file", began)
	all := set("", "8", "it is late")
	holds("nuc", "4", "ann", "it is hot", own)
	holds("home", "8", "ann", "it is late", all)

	w.refused(w.book.SetRunning([]RunningChange{{Key: key, Machine: "nuc", To: "4"}}, "again", fits, owner), "machine.items on nuc is 4 already")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, Machine: "home"}}, "why", fits, owner), "machine.items on home is not set")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}, {Key: key, To: "6"}}, "why", fits, owner), "named twice")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}}, " ", fits, owner), "needs a reason")
	w.refused(w.book.SetRunning([]RunningChange{{Key: key, To: "5"}}, "why", func(r Running) error {
		v, _ := r.Of(key, "home")
		return refuse("home would have %s", v.Value)
	}, owner), "home would have 5")
	set("nuc", "", "it is cool")
	holds("nuc", "8", "ann", "it is late", all)

	events, err := w.book.store.Read(0)
	w.must(err)
	var last runningEvent
	e := events[len(events)-1]
	w.must(with(e, func(v runningEvent) { last = v }))
	if len(last.Changes) != 1 || last.Changes[0] != (RunningChange{Key: key, Machine: "nuc", From: "4"}) || last.Reason != "it is cool" || e.Actor != "ann" || e.Operation != OpRunningSet {
		t.Errorf("the ledger holds %+v", e)
	}
}

func TestOnlyWhoMayAnswerForTheFactoryOrTheOrchestratorChangesARunningSetting(t *testing.T) {
	set := far()
	set.Roles = map[string][]string{"admin": {RightAnswer, RightManage}, "maker": {RightAsk, RightChange}}
	set.People = map[string][]string{"ann": {"admin"}, "bo": {"maker"}}
	w := newWorld(t, set)
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	changes := []RunningChange{{Key: "machine.items", To: "2"}}
	w.refused(w.book.SetRunning(changes, "why", fits, bystander), "this needs the right answer")
	for _, by := range []Actor{{Name: "coder", Kind: ledger.KindAgent}, Client("Claude for ann", "ann")} {
		w.refused(w.book.SetRunning(changes, "why", fits, by), "which only a person has")
	}
	w.must(w.book.SetRunning(changes, "why", fits, owner))
	if got := roleOf(t, w.store); got != "admin" {
		t.Errorf("ann changes it as %q", got)
	}
	w.must(w.book.SetRunning([]RunningChange{{Key: "machine.items", To: "3"}}, "why", fits, orchestrator))
	if got := roleOf(t, w.store); got != Orchestrator {
		t.Errorf("the orchestrator changes it as %q", got)
	}
}

func TestARunningSettingAboveTheNumberOfTheFileIsRefused(t *testing.T) {
	t.Parallel()
	set := limitedTo("one", 3)
	set.Remotes["near"] = far().Remotes["far"]
	w := newWorld(t, set)
	w.must(w.book.TakeRunning(nil, "no file has such a value", satelle))
	to := func(name, value string) error {
		return w.book.SetRunning([]RunningChange{{Key: RemoteLimit(name), To: value}}, "why", fits, owner)
	}
	before, _ := w.book.Head()
	w.refused(to("far", "4"), "remotes.far.limit cannot be 4: the most is 3, the number in remotes.toml")
	if after, _ := w.book.Head(); after != before {
		t.Error("it is refused, and the ledger has a new event")
	}
	for _, value := range []string{"3", "2", ""} {
		w.must(to("far", value))
	}
	w.must(to("near", "9"))
}
