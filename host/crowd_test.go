package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *trial) roomTold() *cloud.Room {
	w.t.Helper()
	return cloud.Host{Prime: true, Serves: true, Offer: w.offer(w.t.Context())}.Room()
}

func TestReadyWorkIsShortOfRoomOnlyWhenNoMachineHasAPlaceForItForLongEnough(t *testing.T) {
	proc(t)
	w := newSmall(t)
	write(t, filepath.Join(w.Root, folder, "workflows", "depends.toml"), "[depends]\ntag = \"after\"\nmet_by = [\"last\"]\n")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Let a story wait for another")
	w.apply()
	for i := range 6 {
		id := fmt.Sprintf("sto_%d", i+1)
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	has := []string{repositoryOf("child"), remoteOf("child")}
	for _, need := range has {
		w.able.found[need] = finding{}
	}
	other := func(o offer) {
		text, err := json.Marshal(o)
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	}
	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	due := func() (a engine.Action, ok bool) {
		t.Helper()
		all, err := w.Book.Due()
		must(t, err)
		i := slices.IndexFunc(all, func(a engine.Action) bool { return a.Item == "sto_4" && a.Works() })
		if i < 0 {
			return a, false
		}
		return all[i], true
	}
	settle := func() {
		t.Helper()
		idle := sh.loop
		idle.Take = func(engine.Action) (string, []string) { return "", nil }
		must(t, idle.Settle(t.Context()))
		all, err := w.Book.Due()
		must(t, err)
		for _, a := range all {
			w.pushed.Store(a.Item, a.Revision.ID)
		}
	}
	var asked time.Time
	after := func(what string, wait time.Duration, want bool) {
		t.Helper()
		w.noteRoom(t.Context(), time.Now().Add(wait))
		if room := w.roomTold(); (room != nil) != want || want && (room.Items != 1 || room.Since.Before(asked) || !slices.Equal(room.Full, []int64{1, 2})) {
			t.Errorf("%s: after %s the room is %+v", what, wait, room)
		}
	}
	asks := func(what string, want bool, change func(*engine.Action)) {
		t.Helper()
		w.crowd.leaves(piece{item: "sto_4"})
		a, ok := due()
		if !ok {
			t.Fatalf("%s: sto_4 is not due", what)
		}
		if change != nil {
			change(&a)
		}
		asked = time.Now()
		sh.loop.Take(a)
		after(what, 14*time.Minute, false)
		after(what, 16*time.Minute, want)
	}
	busy, free := offer{Items: 1, Full: "pressed", Has: has}, offer{Items: 1, Has: has}
	w.count("sto_1", 1)
	w.count("sto_2", 1)
	settle()
	other(busy)
	asks("without the key", false, nil)

	w.parallel("items = 2\n", "items = 2\nroom_after = \"15m\"\n")
	settle()
	asks("all are full", true, nil)
	other(free)
	asks("the other machine has a place", false, nil)
	other(busy)
	asks("a look", false, func(a *engine.Action) { a.Look = &engine.Looking{} })

	asks("before its agent is at its limit", true, nil)
	if _, err := sh.loop.Author(engine.Action{Item: "sto_4", Kind: engine.KindAgent, Agent: "nobody"}); err == nil {
		t.Fatal("an agent that is not there is an author")
	}
	after("what its agent holds back", time.Hour, false)

	asks("before the hold", true, nil)
	conductor := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	must(t, w.Book.Pause("sto_4", "", time.Time{}, "no paper", conductor))
	after("on hold", time.Hour, false)
	must(t, w.Book.Unpause("sto_4", "there is paper", conductor))
	settle()
	after("off hold, before it is given out", time.Hour, false)
	a, _ := due()
	asked = time.Now()
	sh.loop.Take(a)
	after("off hold", 14*time.Minute, false)
	after("off hold", 16*time.Minute, true)

	must(t, w.Book.Describe("sto_4", "", []string{"after:sto_5"}, ann))
	if _, ok := due(); ok {
		t.Fatal("sto_4 waits for no story")
	}
	after("it waits for another story", time.Hour, false)
	must(t, w.Book.Describe("sto_4", "", nil, ann))
	settle()

	w.parallel("[repositories.child]", "[parallel]\nlimit = 2\n[repositories.child]")
	settle()
	if p := w.pace(); p.By != engine.ByLimit {
		t.Fatalf("%+v", p)
	}
	asks("the hard limit holds it back", false, nil)
	w.parallel("limit = 2", "limit = 5")
	settle()
	w.count("sto_3", 1)
	if p := w.pace(); p.By != engine.ByLoad || p.Number != 4 {
		t.Fatalf("%+v", p)
	}
	asks("the load holds the number down and no machine has a place", true, nil)
	other(free)
	asks("the load holds the number down and a machine has a place", false, nil)
}

func TestThePrimeTellsTheOtherMachinesThatWorkWaitsForAPlaceUntilItHasOne(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	s.grace = "room_after = \"1s\"\n"
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "true\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	told := func() *cloud.Room {
		prime, _ := cloud.PrimeOf(b.role.known())
		return prime.Room()
	}
	for _, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is at work", func() bool { return exists(filepath.Join(fl.stage, id)) })
	}
	if room := told(); room != nil {
		t.Errorf("with nothing that waits the room is %+v", room)
	}
	a.raise("sto_3")
	b.until("the other machine hears that work waits", func() bool { return told() != nil })
	if room := told(); room != nil && (room.Items != 1 || !slices.Equal(room.Full, []int64{1, 2})) {
		t.Errorf("the room is %+v", room)
	}
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	b.until("the other machine hears that no work waits", func() bool { return told() == nil })
	a.until("the third is at work", func() bool { return exists(filepath.Join(fl.stage, "sto_3")) })
	for _, id := range []string{"sto_2", "sto_3"} {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	a.until("all have ended", func() bool { return a.ended("sto_1") && a.ended("sto_2") && a.ended("sto_3") })
}

func TestAMachineThatTakesNothingForItsLoadIsNamedWhileItemsWait(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.parallel("items = 2\n", "items = 2\nroom_after = \"15m\"\n")
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	idle := sh.loop
	idle.Take = func(engine.Action) (string, []string) { return "", nil }
	must(t, idle.Settle(t.Context()))
	due, err := w.Book.Due()
	must(t, err)
	of := func(id string) engine.Action {
		return due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })]
	}
	machines := func(full string) {
		text, err := json.Marshal(offer{Items: 1, Full: full})
		must(t, err)
		w.role.know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
	}
	start := time.Now()
	both := []string{"host 1", "host 2"}
	at := func(minutes int, id string, want bool) {
		t.Helper()
		now := start.Add(time.Duration(minutes) * time.Minute)
		for _, other := range []string{"sto_1", "sto_2"} {
			if other == id {
				w.waitsForPlace(t.Context(), of(other), "", both, now)
			} else {
				w.waitsForPlace(t.Context(), of(other), "host 1", nil, now)
			}
		}
		w.noteRoom(t.Context(), now)
		room := w.roomTold()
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

func TestAMachineThatIsAloneOffersThatItsLoadLetsItTakeNothing(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.parallel("items = 2\n", "items = 2\npressure = { io = 20 }\n")
	write(t, filepath.Join(procDir, "pressure", "io"), "some avg10=90.00 avg60=1.00 avg300=0.00 total=1\n")
	c, err := w.Config(t.Context())
	must(t, err)
	w.able.under(c.Machine.Pressure)
	var o offer
	must(t, json.Unmarshal(w.offer(t.Context()), &o))
	if !strings.Contains(o.Full, "under pressure") || o.Pressed != "io" {
		t.Errorf("it offers %+v", o)
	}
}
