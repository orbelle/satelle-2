package share_test

import (
	"bytes"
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
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type tape struct {
	events []ledger.Event
	told   int
}

func (s *tape) Read(after uint64) ([]ledger.Event, error) { return s.events[after:s.told], nil }

func (s *tape) Append([]ledger.Event) error { return fmt.Errorf("a tape is only read") }

func follow(t *testing.T, events []ledger.Event, see func(at time.Time, applied engine.Applied, state engine.State)) {
	t.Helper()
	s := &tape{events: events}
	book, err := engine.Open(s, "tape", time.Now)
	hosttest.Must(t, err)
	for _, e := range events {
		s.told++
		hosttest.Must(t, book.Follow())
		at, err := time.Parse(time.RFC3339Nano, e.At)
		hosttest.Must(t, err)
		book.View(func(applied engine.Applied, state engine.State) { see(at, applied, state) })
	}
}

func mostAtWork(t *testing.T, events []ledger.Event) (most int) {
	t.Helper()
	follow(t, events, func(_ time.Time, _ engine.Applied, state engine.State) {
		n := 0
		for _, it := range state.Items {
			if it.Place != "" || it.AtWork() {
				n++
			}
		}
		most = max(most, n)
	})
	return most
}

func TestTheFactoryNeverPassesItsHardLimit(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "[parallel]\nlimit = 2\n", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	fl.BothWork()
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.RaiseAt("sto_3")
	a.RaiseAt("sto_4")

	of := a.Clone()
	hosttest.Git(t, of.Child, "remote", "set-url", "origin", fl.Bare)
	c := s.Member(of, false)
	_, err := c.Join(t.Context(), c.Server, "")
	hosttest.Must(t, err)
	c.ServeNow()
	fl.Hosts = append(fl.Hosts, c)
	fl.Ready()
	a.Lists("sto_3", func(s work.Status) []factory.Line { return s.Places }, "the factory works on 2 of 2 items")
	a.Until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })

	a.Stop()
	var prime *hosttest.Member
	b.Until("another is prime", func() bool {
		for _, m := range []*hosttest.Member{b, c} {
			if term, may := m.Role.May(); may && term != 0 {
				prime = m
			}
		}
		return prime != nil
	})
	ids := []string{"sto_1", "sto_2", "sto_3", "sto_4"}
	working := func() (n int) {
		for _, id := range ids {
			if prime.Runs(id) != "" {
				n++
			}
		}
		return n
	}
	prime.Until("the next prime fills the place", func() bool { return working() == 2 })
	a.ServeNow()
	a.Until("the first comes back", func() bool {
		return slices.ContainsFunc(b.Role.Known(), func(h cloud.Host) bool { return h.ID == 1 && h.Serves })
	})
	time.Sleep(factory.Again + factory.Every)
	for _, id := range ids {
		hosttest.Write(t, filepath.Join(fl.Folder, "open-"+id), "")
	}
	for _, id := range ids {
		b.Until(id+" ends", func() bool { return b.Ended(id) })
	}
	if most := mostAtWork(t, b.Events0()); most != 2 {
		t.Errorf("AC1: %d were at work at once", most)
	}
}

func TestWithoutTheSettingNothingChanges(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Held()
	fl.BothWork()
	a := fl.Hosts[0]
	now, err := a.Status(t.Context())
	hosttest.Must(t, err)
	if now.Parallel != nil || len(a.Paces()) != 0 {
		t.Errorf("AC1: %+v %+v", now.Parallel, a.Paces())
	}
	fl.OpenItem("sto_1", "sto_2")
}

func TestTheNumberOfEachMachineComesFromItsLoad(t *testing.T) {
	w := hosttest.NewSmall(t)
	hosttest.Proc(t)
	w.CheckPasses()
	w.Stories(4)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 4\n")
	start := time.Now()
	measures := func(n int) {
		for i := range n {
			start = start.Add(factory.Measuring)
			hosttest.Must(t, w.Measure(t.Context(), start))
			if factory.Exists(filepath.Join(factory.ProcDir, "stat")) {
				hosttest.Stat(t, 100*(i+1), 0)
			}
		}
	}
	measures(8)
	if p := w.Pace(); p.Number != 4 || p.By != engine.ByLimit {
		t.Errorf("AC2: what cannot be read lowers the number: %+v", p)
	}
	hosttest.Stat(t, 0, 0)
	measures(7)
	if p := w.Pace(); p.Number != 3 || p.By != engine.ByLoad || !strings.Contains(p.Reason, "this machine takes 3 of at most 4, cpu use is 100% and the most is 85%") {
		t.Errorf("AC2: under load it is %+v", p)
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
		a := engine.Action{Item: id, Kind: engine.KindCommand, Step: "first"}
		who, why, full := w.Assign(t.Context(), a)
		if id == "sto_4" {
			if who != "" || why != "the factory works on 3 of 3 items" || !slices.Contains(full, factory.Worker) {
				t.Errorf("AC2: the fourth is given to %q: %s", who, why)
			}
			break
		}
		if who != factory.Worker {
			t.Fatalf("AC2: %s is not given out: %s", id, why)
		}
		w.Begin(id, factory.Worker)
	}

	other := func(takes int) offertest.Received {
		text, err := hosttest.OfferText(factory.Offer{Items: takes, Load: &cloud.Load{Number: takes, Most: 4, Why: "it is hot"}})
		hosttest.Must(t, err)
		return text
	}
	hosts := []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: other(1)}}
	w.Role.Know(hosts)
	if p := w.Pace(); p.Number != 4 || p.By != engine.ByLimit {
		t.Errorf("AC2: two machines that take 3 and 1 make %+v", p)
	}
	hosts[1].Serves = false
	if p := w.Pace(); p.Number != 3 || p.By != engine.ByLoad || !strings.Contains(p.Reason, "m1 takes 3 of at most 4") {
		t.Errorf("AC2: a machine that does not serve counts: %+v", p)
	}
}

func TestWithoutAHardLimitTheMachinesThatServeMakeTheNumber(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = -1\n[machines.work]\nalias = \"desk\"\n[machines.home]\nalias = \"box\"\n"})
	w.Parallel("[machine]\n", "[machine]\n[parallel]\n")
	w.Sets("", "max_stories=2")
	w.Sets("work", "max_stories=3")
	w.Sets("home", "max_stories=1")
	home := factory.Offer{Items: 1}
	is := func(when string, want engine.Pace) {
		t.Helper()
		p := w.Pace()
		if !strings.Contains(p.Reason, want.Reason) {
			t.Errorf("%s the reason is %q", when, p.Reason)
		}
		if want.Reason = p.Reason; p.Number != want.Number || p.Limit != want.Limit || p.Reach != want.Reach || p.By != want.By {
			t.Errorf("%s it is %+v, and not %+v", when, p, want)
		}
	}
	w.ThreeMachines(2, factory.Offer{Items: 2, Load: &cloud.Load{Number: 2, Most: 3, Why: "it is hot"}}, home)
	is("with one that takes fewer for its load", engine.Pace{Number: 5, Limit: 6, Reach: 6, By: engine.ByLoad, Reason: "m2 takes 2 of at most 3, it is hot"})
	w.ThreeMachines(2, factory.Offer{Items: 3}, home)
	is("with 2, 3 and 1 places", engine.Pace{Number: 6, Limit: 6, Reach: 6, By: engine.ByMachines})

	w.ReadyItems(7)
	goes := func(id string) (who, why string) {
		who, why, _ = w.Assign(t.Context(), engine.Action{Item: id, Kind: engine.KindCommand, Step: "first"})
		return who, why
	}
	for i, who := range []string{"host 1", "host 1", "host 2", "host 2", "host 2"} {
		w.Begin(fmt.Sprintf("sto_%d", i+1), who)
	}
	if who, why := goes("sto_6"); who != "host 3" {
		t.Errorf("with one place free on the third machine the sixth goes to %q: %s", who, why)
	}
	w.Begin("sto_6", "host 3")
	if who, why := goes("sto_7"); who != "" || why != "the factory works on 6 of 6 items" {
		t.Errorf("with all places taken the seventh goes to %q: %s", who, why)
	}
	w.Put(map[string]string{factory.MachinesFile: "[machines.nut]\nmax_stories = 2\n[machines.home]\nmax_stories = 1\n"})
	w.Sets("work", "max_stories=")
	w.ThreeMachines(2, factory.Offer{Items: 3, MaxStories: 5}, home)
	is("with one that said 5 and works on 3", engine.Pace{Number: 6, Limit: 8, Reach: 8, By: engine.ByLoad})
}

func TestAnItemThatWaitsForThePaceNamesTheMachineThatTakesNothingNew(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 3\n[machines.nut]\nmax_stories = 2\n[machines.work]\nalias = \"desk\"\n[machines.home]\nalias = \"box\"\n"})
	w.Parallel("[machine]\n", "[machine]\n[parallel]\n")
	w.ThreeMachines(2, factory.Offer{Items: 3}, factory.Offer{Items: 1})
	w.ReadyItems(5)
	number := func(when string, want int) {
		t.Helper()
		if p := w.Pace(); p.Number != want {
			t.Errorf("%s the number is %d, and not %d: %s", when, p.Number, want, p.Reason)
		}
	}
	waits := func(when, want string) {
		t.Helper()
		who, why, _ := w.Assign(t.Context(), engine.Action{Item: "sto_5", Kind: engine.KindCommand, Step: "first"})
		if who != "" || why != want {
			t.Errorf("%s the next goes to %q: %q, and not %q", when, who, why, want)
		}
	}
	w.Sets("home", "max_stories=1")
	number("with 2, 3 and 1 places", 6)
	w.Sets("work", "max_stories=0")
	number("with an empty machine that takes nothing new", 3)
	w.Begin("sto_1", "host 2")
	number("while it still works on one", 4)
	for i, who := range []string{"host 1", "host 1", "host 3"} {
		w.Begin(fmt.Sprintf("sto_%d", i+2), who)
	}
	waits("without a hard limit", "the factory works on 4 of 4 items; m2: "+share.NothingNew)
	w.Sets("", "parallel.limit=4")
	number("with a hard limit", 4)
	waits("with a hard limit", "the factory works on 4 of 4 items")
}

func TestAMachineAtMinusOneAddsThePlacesThatItsLoadAllows(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Stories(-1)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\n")
	hosts := func(this, other, others int) {
		t.Helper()
		w.Gauge.Governor = factory.Governor{Number: this, Dynamic: true}
		free := factory.Offer{Items: other, Load: &cloud.Load{Number: other, Most: other, Why: "it is calm", Dynamic: true}}
		w.ThreeMachines(this, free, factory.Offer{Items: others, Load: &cloud.Load{Number: others, Most: others, Why: "it is calm", Dynamic: true}})
	}
	for _, c := range []struct{ this, other, others, number int }{{2, 1, 1, 4}, {2, 2, 1, 5}, {3, 2, 1, 6}, {1, 2, 1, 4}} {
		hosts(c.this, c.other, c.others)
		if p := w.Pace(); p.Number != c.number || p.Limit != c.number || p.By != engine.ByMachines {
			t.Errorf("%d, %d and %d places make %+v", c.this, c.other, c.others, p)
		}
	}
	w.ReadyItems(6)
	for i := range 3 {
		w.Begin(fmt.Sprintf("sto_%d", i+1), "host 1")
	}
	hosts(1, 1, 1)
	w.Pace()
	for i, want := range []string{"host 2", "host 3"} {
		id := fmt.Sprintf("sto_%d", i+4)
		who, why, _ := w.Assign(t.Context(), engine.Action{Item: id, Kind: engine.KindCommand, Step: "first"})
		if who != want {
			t.Fatalf("while the first machine works on 3 of its 1, %s goes to %q, and not to %s: %s", id, who, want, why)
		}
		w.Begin(id, who)
	}
	if who, why, _ := w.Assign(t.Context(), engine.Action{Item: "sto_6", Kind: engine.KindCommand, Step: "first"}); who != "" || why != "the factory works on 5 of 5 items" {
		t.Errorf("with all places taken the next goes to %q: %s", who, why)
	}
}

func TestAMachineThatJoinsAddsItsPlacesUntilItLeaves(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "[parallel]\nhistory = \"2d\"\n", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	fl.BothWork()
	a := fl.Hosts[0]
	number := func(want int) {
		t.Helper()
		a.Until(fmt.Sprintf("the number is %d", want), func() bool {
			now, err := a.Status(t.Context())
			hosttest.Must(t, err)
			return now.Parallel.Number == want && now.Parallel.Limit == want && now.Parallel.By == engine.ByMachines
		})
	}
	places := func(s work.Status) []factory.Line { return s.Places }
	number(2)
	a.RaiseAt("sto_3")
	a.Lists("sto_3", places, "the factory works on 2 of 2 items")

	of := a.Clone()
	hosttest.Git(t, of.Child, "remote", "set-url", "origin", fl.Bare)
	c := s.Member(of, false)
	_, err := c.Join(t.Context(), c.Server, "")
	hosttest.Must(t, err)
	c.ServeNow()
	a.Until("the third story is at work on the machine that joined", func() bool { return a.Runs("sto_3") == "host 3" })
	number(3)
	fl.OpenItem("sto_3")
	c.Stop()
	number(2)
	a.RaiseAt("sto_4")
	a.Lists("sto_4", places, "the factory works on 2 of 2 items")
	fl.OpenItem("sto_1", "sto_2", "sto_4")
	if most := mostAtWork(t, a.Events0()); most != 3 {
		t.Errorf("%d were at work at once", most)
	}
	for _, e := range a.Events0() {
		if e.Operation == engine.OpRunningSet {
			t.Errorf("a setting was changed: %s", e.Evidence)
		}
	}
}

func TestReadyWorkStartsOnTheMachineWithRoomWhileAnotherHasMoreThanItMayTake(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Stories(24)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 24\n")
	w.ReadyItems(7)
	for i, who := range []string{"host 1", "host 1", "host 1", "host 2"} {
		w.Begin(fmt.Sprintf("sto_%d", i+1), who)
	}
	w.ThreeMachines(1, factory.Offer{Items: 1}, factory.Offer{Items: 2})
	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	goes := func(id, want string) {
		t.Helper()
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if i < 0 {
			t.Fatalf("%s is not due: %+v", id, due)
		}
		who, _ := sh.Loop.Take(due[i])
		if who != want {
			_, why, _ := w.Assign(t.Context(), due[i])
			t.Fatalf("%s goes to %q and not to %q: %s", id, who, want, why)
		}
		if who == "" {
			return
		}
		w.Begin(id, who)
		it, err := w.Item(id)
		hosttest.Must(t, err)
		if got := it.Open[""]; got.Worker != want {
			t.Errorf("%s is started as %+v", id, got)
		}
	}
	says := func(runs, number int) string {
		t.Helper()
		w.Pace()
		now, err := w.Status(t.Context())
		hosttest.Must(t, err)
		p := now.Parallel
		if p == nil || p.Runs != runs || p.Number != number {
			t.Fatalf("status says %+v, and not that %d run of %d", p, runs, number)
		}
		return p.Reason
	}
	if why := says(4, 6); !strings.Contains(why, "m1 takes 1 of at most 24 and works on 3, it is hot") {
		t.Errorf("status does not name the machine that has too many: %s", why)
	}
	goes("sto_5", "host 3")
	goes("sto_6", "host 3")
	goes("sto_7", "")
	says(6, 6)

	hosttest.Must(t, w.Book.Lapse("sto_6", "host 3", "it is over", factory.Satelle))
	w.Parallel("limit = 24", "limit = 5")
	if p := w.Pace(); p.Number != 5 || p.By != engine.ByLimit {
		t.Errorf("with a hard limit of 5 it is %+v", p)
	}
	if who, why, _ := w.Assign(t.Context(), engine.Action{Item: "sto_7", Kind: engine.KindCommand, Step: "first"}); who != "" || why != "the factory works on 5 of 5 items" {
		t.Errorf("above the hard limit it goes to %q: %s", who, why)
	}
}

func TestAMachineThatStillFinishesAnItemGetsNoNewOneInItsPlace(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Stories(24)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 24\n")
	w.ReadyItems(3)
	w.Begin("sto_1", "host 1")
	a := engine.Action{Item: "sto_3", Kind: engine.KindCommand, Step: "first"}
	for _, home := range []struct {
		takes  int
		number int
		want   string
	}{{1, 3, "host 3"}, {0, 2, ""}} {
		w.ThreeMachines(1, factory.Offer{Items: 1, Drains: []string{"sto_2"}}, factory.Offer{Items: home.takes})
		if p := w.Pace(); p.Number != home.number {
			t.Errorf("when home takes %d it is %+v", home.takes, p)
		}
		if who, why, _ := w.Assign(t.Context(), a); who != home.want {
			t.Errorf("when home takes %d it goes to %q and not to %q: %s", home.takes, who, home.want, why)
		}
	}
}

func TestAStoryIsParkedAtTheEndOfItsStep(t *testing.T) {
	hosttest.Proc(t)
	stage := t.TempDir()
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.TwoSteps, "workflows/rules.toml": hosttest.Seen,
		"scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hosttest.Hold, "scripts/look": "#!/bin/sh\ntest -e made-$SATELLE_ITEM\n"})
	m.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 2\n")
	m.Edit("workflows/small.toml", "command = \"hold\"", "command = \"hold\"\ngates = [\"seen\"]")
	m.Put(nil)
	m.Left(2, time.Now())
	m.ServeNow()
	for _, id := range []string{"sto_1", "sto_2"} {
		m.RaiseAt(id)
		m.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(stage, id)) })
	}
	m.RaiseAt("sto_3")
	m.Sets("", "parallel.limit=1")
	m.Until("the number is 1", func() bool {
		all := m.Paces()
		return len(all) != 0 && all[len(all)-1].Number == 1
	})
	hosttest.Write(t, filepath.Join(stage, "open-sto_1"), "")
	m.Lists("sto_1", func(s work.Status) []factory.Line { return s.Places }, "the factory works on 1 of 1 items")
	if it, err := m.Item("sto_1"); err != nil || it.Step != "second" || len(m.Did("sto_2", engine.OpLapsed)) != 0 {
		t.Errorf("AC4: the first is parked at %s, %v", it.Step, err)
	}
	now, err := m.Status(t.Context())
	hosttest.Must(t, err)
	if p := now.Parallel; p == nil || p.Runs != 1 || p.Parked != 1 || p.Number != 1 || p.Limit != 1 {
		t.Errorf("AC5: %+v", p)
	}
	for _, id := range []string{"sto_2", "sto_3"} {
		hosttest.Write(t, filepath.Join(stage, "open-"+id), "")
	}
	m.Until("all end", func() bool { return m.Ended("sto_1") && m.Ended("sto_2") && m.Ended("sto_3") })
	var went []string
	for _, e := range m.Events0() {
		if e.Operation == engine.OpStarted {
			var a engine.Action
			hosttest.Must(t, json.Unmarshal([]byte(e.Evidence), &a))
			went = append(went, strings.TrimSpace(e.Subject+" "+e.Station+" "+a.Gate))
		}
	}
	want := []string{"sto_1 first", "sto_2 first", "sto_1 first seen", "sto_2 first seen"}
	if !slices.Equal(went[:4], want) || slices.Index(went, "sto_3 first") < slices.Index(went, "sto_1 second") || slices.Index(went, "sto_3 first") < slices.Index(went, "sto_2 second") {
		t.Errorf("AC4: the order is %q", went)
	}
}

func TestFewerNewStoriesStartWhileManyWait(t *testing.T) {
	for name, config := range map[string]string{
		"with a hard limit": "room_after = \"15m\"\n[parallel]\nlimit = 3\nwaiting = 1\n",
		"without one":       "room_after = \"15m\"\n[parallel]\nwaiting = 1\n",
	} {
		t.Run(name, func(t *testing.T) { fewerStart(t, config) })
	}
}

func fewerStart(t *testing.T, config string) {
	t.Helper()
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.CheckPasses()
	w.Put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"asked\"\n[steps.asked]\nperson = \"owner\"\npass = \"third\"\n[steps.third]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"})
	w.Stories(3)
	w.Parallel("[machine]\n", "[machine]\n"+config)
	refused := func(id string) string {
		_, why, full := w.Assign(t.Context(), engine.Action{Item: id, Kind: engine.KindCommand})
		if (why != "") != (len(full) != 0) {
			t.Errorf("AC4: %s is refused with %q and %v", id, why, full)
		}
		return why
	}
	create := func(id string) {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	for _, id := range []string{"sto_7", "sto_8"} {
		create(id)
	}
	for i, id := range []string{"sto_1", "sto_2", "sto_3"} {
		create(id)
		w.CarryKinds(id, engine.KindCommand, engine.KindMove, engine.KindPerson)
		if i == 0 {
			w.Begin("sto_7", factory.Worker)
			if why := refused("sto_8"); why != "" {
				t.Errorf("AC4: one waits, and a new one is refused: %s", why)
			}
			hosttest.Must(t, w.Book.Lapse("sto_7", factory.Worker, "it is over", factory.Satelle))
		}
	}
	if why := refused("sto_7"); why != "" {
		t.Errorf("AC4: nothing runs, and a new one is refused: %s", why)
	}
	w.Begin("sto_7", factory.Worker)
	if why := refused("sto_8"); why != "the factory works on 1 items, and starts a new one below 1 while 3 begun ones wait" {
		t.Errorf("AC4: three wait, and of a new one it says %q", why)
	}
	if w.WaitsForPlace(t.Context(), engine.Action{Item: "sto_8", Kind: engine.KindCommand}, "", []string{factory.Worker}, time.Now()); len(w.Crowd.Waits) != 0 {
		t.Errorf("a new one that begun ones hold back waits for a place: %+v", w.Crowd.Waits)
	}
	it, err := w.Item("sto_1")
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Finish(it.Open[""].Answer(engine.Passed, "yes"), hosttest.Ann))
	w.CarryKinds("sto_1", engine.KindMove)
	if why := refused("sto_1"); why != "" {
		t.Errorf("AC4: one that waited is held up as if it were new: %s", why)
	}
}

func TestOnlyAChangeOfTheNumberIsRecorded(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Stories(4)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 4\n")
	reads := func(number, cpu int) {
		w.Gauge.Last = &cloud.Load{Number: number, Most: 4, Why: fmt.Sprintf("cpu use is %d%%", cpu)}
		w.Pace()
	}
	for cpu := range 20 {
		reads(4, cpu)
	}
	if got := w.Paces(); len(got) != 1 || got[0].Number != 4 {
		t.Fatalf("AC6: twenty measurements are recorded as %+v", got)
	}
	for cpu := range 20 {
		reads(2, 80+cpu)
	}
	got := w.Paces()
	if want := (engine.Pace{Number: 2, Limit: 4, History: 4, By: engine.ByLoad, Reason: "this machine takes 2 of at most 4, cpu use is 80%"}); len(got) != 2 || got[1] != want {
		t.Fatalf("AC6: %+v", got)
	}
	next, err := host.Open(w.Root)
	hosttest.Must(t, err)
	defer next.Close()
	next.Gauge.Last = w.Gauge.Last
	hosttest.Must(t, next.NotePace(t.Context()))
	if n := len(w.Paces()); n != 2 {
		t.Errorf("AC6: the next prime records the same number again: %d", n)
	}
	w.Stories(2)
	w.Parallel("[parallel]\nlimit = 4\n", "")
	w.Pace()
	w.Pace()
	if got := w.Paces(); len(got) != 3 || got[2].Limit != 0 {
		t.Errorf("AC6: without the setting %+v", got)
	}
}

func replay(t *testing.T, events []ledger.Event, p engine.Parallel, since time.Time, load func(time.Time) (int, string)) (lines []string) {
	t.Helper()
	var last engine.Pace
	follow(t, events, func(at time.Time, applied engine.Applied, state engine.State) {
		state.Pace = last
		number, why := load(at)
		pace, changed := applied.Pace(state, at, p, number, why)
		if last = pace; changed && !at.Before(since) {
			lines = append(lines, fmt.Sprintf("%s %d by %s: %s", at.UTC().Format("02 15:04"), pace.Number, pace.By, pace.Reason))
		}
	})
	return lines
}

func TestARecordedLedgerIsReplayedAgainstMadeUpLoads(t *testing.T) {
	data, err := os.ReadFile("testdata/parallel.jsonl")
	hosttest.Must(t, err)
	var events []ledger.Event
	for lines := json.NewDecoder(bytes.NewReader(data)); lines.More(); {
		var e ledger.Event
		hosttest.Must(t, lines.Decode(&e))
		events = append(events, e)
	}
	hosttest.Must(t, ledger.Verify(events))
	p := engine.Parallel{Limit: 3, History: engine.Duration(24 * time.Hour), Least: 3, Raise: engine.Duration(6 * time.Hour), Waiting: 3}
	got := replay(t, events, p, time.Time{}, func(at time.Time) (int, string) {
		if at.Hour() == 1 && at.Day() == 1 {
			return 1, "the machine is hot"
		}
		return 6, ""
	})
	want := []string{
		"01 00:00 3 by limit: neither the load nor the history asks for fewer",
		"01 01:00 1 by load: the machine is hot",
		"01 02:00 3 by limit: neither the load nor the history asks for fewer",
		"01 05:00 2 by history: of workflow small, 3 stories with 3 or more at once finish 1.00 an hour and 4 with fewer finish 2.00",
		"01 12:00 3 by limit: neither the load nor the history asks for fewer",
	}
	if !slices.Equal(got, want) {
		t.Errorf("AC8: the numbers are\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	path := os.Getenv("SATELLE_REPLAY")
	if path == "" {
		return
	}
	store, err := factory.OpenStoreAs(path, "ro")
	hosttest.Must(t, err)
	defer store.Close()
	events, err = store.Read(0)
	hosttest.Must(t, err)
	end, err := time.Parse(time.RFC3339Nano, events[len(events)-1].At)
	hosttest.Must(t, err)
	p = engine.Parallel{Limit: 6}
	factory.Assume(&p)
	t.Logf("the last 24 hours of %s:\n%s", path, strings.Join(replay(t, events, p, end.Add(-24*time.Hour), func(time.Time) (int, string) { return p.Limit, "" }), "\n"))
}

func TestAnItemThatLostItsPlaceTakesNoOtherOnTop(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"small\"\ngates = [\"seen\"]", 1), "workflows/rules.toml": hosttest.Seen, "scripts/look": "#!/bin/sh\n"})
	w.Stories(1)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 1\n")
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
	}
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	asks := func(f *host.Factory, id, want string) {
		t.Helper()
		if why := f.Paced(c, engine.Action{Item: id}); why != want {
			t.Errorf("AC1: %s is told %q and not %q", id, why, want)
		}
	}
	const full, missing = "the factory works on 1 of 1 items", "a secret is missing"
	asks(w.Factory, "sto_1", "")
	r := w.Begin("sto_1", factory.Worker).Answer(engine.Passed, "")
	r.After = &engine.Revision{ID: "made"}
	hosttest.Must(t, w.Book.Finish(r, factory.Satelle))
	next, err := host.Open(w.Root)
	hosttest.Must(t, err)
	defer next.Close()
	for _, f := range []*host.Factory{w.Factory, next} {
		asks(f, "sto_2", full)
		asks(f, "sto_1", "")
	}
	for range 3 {
		hosttest.Must(t, w.Meets("sto_1", missing, false))
	}
	asks(w.Factory, "sto_2", full)
	w.Waits.Store("sto_1", factory.Obstacle{Why: missing, Since: time.Now().Add(-share.Patient)})
	for range 3 {
		hosttest.Must(t, w.Meets("sto_1", missing, false))
	}
	if left := (&hosttest.Member{Trial: w}).Did("sto_1", engine.OpLeft); len(left) != 1 || left[0].Reason != missing {
		t.Errorf("AC1: it gives its place up as %+v", left)
	}
	asks(w.Factory, "sto_2", "")
	w.Begin("sto_2", factory.Worker)
	asks(w.Factory, "sto_1", full)
	hosttest.Must(t, next.Book.Follow())
	asks(next, "sto_1", full)
	asks(next, "sto_2", "")
	if most := mostAtWork(t, (&hosttest.Member{Trial: w}).Events0()); most != 1 {
		t.Errorf("AC1: %d were at work at once", most)
	}
}

func TestAMachineWhoseItemsAreLoweredTakesNoNewOneUntilItIsBelowWhileTheOtherGoesOn(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	fl := s.Fleet(2, "", map[string]string{"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n"}, map[string]string{"hold": hosttest.Hold})
	fl.Ready()
	a := fl.Hosts[0]
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET machine = 'attic' WHERE id = 2")
	second := func() (o factory.Offer) {
		for _, h := range a.Role.Known() {
			if h.ID == 2 && h.Machine == "attic" {
				o, _ = factory.Offered(h)
			}
		}
		return o
	}
	a.Until("the second machine has its own name and takes two", func() bool { return second().Items == 2 })
	at := func(who string) (ids []string) {
		for i := range 8 {
			if id := fmt.Sprintf("sto_%d", i+1); a.Runs(id) == who {
				ids = append(ids, id)
			}
		}
		return ids
	}
	is := func(first, other int) func() bool {
		return func() bool { return len(at("host 1")) == first && len(at("host 2")) == other }
	}
	for i := range 4 {
		a.RaiseAt(fmt.Sprintf("sto_%d", i+1))
	}
	a.Until("both work on two", is(2, 2))
	theirs := at("host 2")

	a.Sets("attic", "max_stories=1")
	a.Until("the prime knows that it takes one", func() bool { return second().Items == 1 })
	if !slices.Equal(at("host 2"), theirs) {
		t.Errorf("it works on %v, and no longer on %v", at("host 2"), theirs)
	}
	next := 5
	goesToTheFirst := func(when string, other int) {
		t.Helper()
		id := fmt.Sprintf("sto_%d", next)
		next++
		a.RaiseAt(id)
		fl.OpenItem(at("host 1")[0])
		a.Until("a new one goes to the first machine "+when, func() bool { return a.Runs(id) == "host 1" })
		if got := at("host 2"); len(got) != other {
			t.Errorf("%s it works on %v", when, got)
		}
	}
	goesToTheFirst("while the second has two", 2)
	fl.OpenItem(theirs[0])
	goesToTheFirst("while the second has one", 1)
	a.RaiseAt("sto_7")
	fl.OpenItem(theirs[1])
	a.Until("the second takes one again when it has none", func() bool { return a.Runs("sto_7") == "host 2" })
	fl.OpenItem(append(at("host 1"), "sto_7")...)
	for i := range 7 {
		id := fmt.Sprintf("sto_%d", i+1)
		if n := len(a.Did(id, engine.OpStarted)); n != 1 || len(a.Did(id, engine.OpLapsed)) != 0 {
			t.Errorf("the step of %s was begun %d times", id, n)
		}
	}
}
