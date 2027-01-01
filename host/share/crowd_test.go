package share_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestReadyWorkIsShortOfRoomOnlyWhenNoMachineHasAPlaceForItForLongEnough(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "depends.toml"), "[depends]\ntag = \"after\"\nmet_by = [\"last\"]\n")
	hosttest.Git(t, w.Root, "add", "--all")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Let a story wait for another")
	w.ApplyNow()
	for i := range 6 {
		id := fmt.Sprintf("sto_%d", i+1)
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	for _, need := range has {
		w.HoldsAll(need)
	}
	other := func(o factory.Offer) {
		text, err := hosttest.OfferText(o)
		hosttest.Must(t, err)
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	}
	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	due := func() (a engine.Action, ok bool) {
		t.Helper()
		all, err := w.Book.Due()
		hosttest.Must(t, err)
		i := slices.IndexFunc(all, func(a engine.Action) bool { return a.Item == "sto_4" && a.Works() })
		if i < 0 {
			return a, false
		}
		return all[i], true
	}
	settle := func() {
		t.Helper()
		idle := sh.Loop
		idle.Take = func(engine.Action) (string, []string) { return "", nil }
		hosttest.Must(t, idle.Settle(t.Context()))
		all, err := w.Book.Due()
		hosttest.Must(t, err)
		for _, a := range all {
			w.Pushes(a.Item, a.Revision.ID)
		}
	}
	var asked time.Time
	after := func(what string, wait time.Duration, want bool) {
		t.Helper()
		w.NoteRoom(t.Context(), time.Now().Add(wait))
		if room := w.RoomTold(); (room != nil) != want || want && (room.Items != 1 || room.Since.Before(asked) || !slices.Equal(room.Full, []int64{1, 2})) {
			t.Errorf("%s: after %s the room is %+v", what, wait, room)
		}
	}
	asks := func(what string, want bool, change func(*engine.Action)) {
		t.Helper()
		w.Crowd.Leaves(factory.Piece{Item: "sto_4"})
		a, ok := due()
		if !ok {
			t.Fatalf("%s: sto_4 is not due", what)
		}
		if change != nil {
			change(&a)
		}
		asked = time.Now()
		sh.Loop.Take(a)
		after(what, 14*time.Minute, false)
		after(what, 16*time.Minute, want)
	}
	busy, free := factory.Offer{Items: 1, Full: "pressed", Has: has}, factory.Offer{Items: 1, Has: has}
	w.Count("sto_1", 1)
	w.Count("sto_2", 1)
	settle()
	other(busy)
	asks("without the key", false, nil)

	w.Parallel("[machine]\n", "[machine]\nroom_after = \"15m\"\n")
	settle()
	asks("all are full", true, nil)
	other(free)
	asks("the other machine has a place", false, nil)
	w.Pushed.Clear()
	asks("its commit is on its way to a machine that has a place", false, nil)
	settle()
	other(busy)
	asks("a look", false, func(a *engine.Action) { a.Look = &engine.Looking{} })

	asks("before its agent is at its limit", true, nil)
	if _, err := sh.Loop.Author(engine.Action{Item: "sto_4", Kind: engine.KindAgent, Agent: "nobody"}); err == nil {
		t.Fatal("an agent that is not there is an author")
	}
	after("what its agent holds back", time.Hour, false)

	asks("before the hold", true, nil)
	conductor := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	hosttest.Must(t, w.Book.Pause("sto_4", "", time.Time{}, "no paper", conductor))
	after("on hold", time.Hour, false)
	hosttest.Must(t, w.Book.Unpause("sto_4", "there is paper", conductor))
	settle()
	after("off hold, before it is given out", time.Hour, false)
	a, _ := due()
	asked = time.Now()
	sh.Loop.Take(a)
	after("off hold", 14*time.Minute, false)
	after("off hold", 16*time.Minute, true)

	hosttest.Must(t, w.Book.Describe("sto_4", "", []string{"after:sto_5"}, hosttest.Ann))
	if _, ok := due(); ok {
		t.Fatal("sto_4 waits for no story")
	}
	after("it waits for another story", time.Hour, false)
	hosttest.Must(t, w.Book.Describe("sto_4", "", nil, hosttest.Ann))
	settle()

	w.Parallel("[repositories.child]", "[parallel]\nlimit = 2\n[repositories.child]")
	settle()
	if p := w.Pace(); p.By != engine.ByLimit {
		t.Fatalf("%+v", p)
	}
	asks("the hard limit holds it back", false, nil)
	w.Parallel("limit = 2", "limit = 5")
	settle()
	w.Count("sto_3", 1)
	if p := w.Pace(); p.By != engine.ByLoad || p.Number != 4 {
		t.Fatalf("%+v", p)
	}
	asks("the load holds the number down and no machine has a place", true, nil)
	other(free)
	asks("the load holds the number down and a machine has a place", false, nil)
}

func TestThePrimeTellsTheOtherMachinesThatWorkWaitsForAPlaceUntilItHasOne(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = "room_after = \"1s\"\n"
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "true\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	told := func() *cloud.Room {
		prime, _ := cloud.PrimeOf(b.Role.Known())
		return prime.Room()
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		a.RaiseAt(id)
		a.Until(id+" is at work", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
	}
	b.Until("the other machine hears of no work that waits", func() bool { return told() == nil })
	a.RaiseAt("sto_3")
	b.Until("the other machine hears that work waits and that both are full", func() bool {
		room := told()
		return room != nil && room.Items == 1 && slices.Equal(room.Full, []int64{1, 2})
	})
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	b.Until("the other machine hears that no work waits", func() bool { return told() == nil })
	a.Until("the third is at work", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_3")) })
	for _, id := range []string{"sto_2", "sto_3"} {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	a.Until("all have ended", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") && a.Ended("sto_3") })
}

func TestAMachineThatTakesNothingForItsLoadIsNamedWhileItemsWait(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Parallel("[machine]\n", "[machine]\nroom_after = \"15m\"\n")
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	idle := sh.Loop
	idle.Take = func(engine.Action) (string, []string) { return "", nil }
	hosttest.Must(t, idle.Settle(t.Context()))
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	of := func(id string) engine.Action {
		return due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })]
	}
	machines := func(full string) {
		text, err := hosttest.OfferText(factory.Offer{Items: 1, Full: full})
		hosttest.Must(t, err)
		w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	}
	start := time.Now()
	both := []string{"host 1", "host 2"}
	at := func(minutes int, id string, want bool) {
		t.Helper()
		now := start.Add(time.Duration(minutes) * time.Minute)
		for _, other := range []string{"sto_1", "sto_2"} {
			if other == id {
				w.WaitsForPlace(t.Context(), of(other), "", both, now)
			} else {
				w.WaitsForPlace(t.Context(), of(other), "host 1", nil, now)
			}
		}
		w.NoteRoom(t.Context(), now)
		room := w.RoomTold()
		if (room != nil) != want || want && (room.Items != 1 || !slices.Contains(room.Full, 2)) {
			t.Errorf("after %d minutes the room is %+v", minutes, room)
		}
	}
	machines("this machine is under pressure")
	at(0, "sto_1", false)
	at(8, "sto_2", false)
	at(16, "sto_1", true)
	at(17, "", false)
	at(18, "sto_1", false)
	at(26, "sto_2", false)
	machines("")
	at(27, "sto_1", false)
	machines("this machine is under pressure")
	at(34, "sto_2", false)
	at(42, "sto_1", false)
	at(50, "sto_2", true)
}
