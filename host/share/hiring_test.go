package share_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestAMachineIsStartedForWorkThatNoMachineHasRoomForUpToTheMost(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "1h", "", "", "orchestrator", "builder")
	h.A.Keeps("a-value-of-one-4801")
	h.Busy("sto_1")
	for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
		h.A.RaiseAt(id)
	}
	h.Shows(share.PoolRole{Role: "builder", Waiting: 3, There: 2, Coming: 2, Wanted: 2, Most: 2})
	h.A.RaiseAs("sto_heavy", "child", "heavy")
	h.Shows(share.PoolRole{Role: "tester", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 1})
	want := []string{"start builder", "start builder", "start tester"}
	h.StaysSo(want...)
	if p := h.Pool(h.A); p.Used != "3 of 20 hours" || p.Why != "" || p.Failure != nil || p.Call != "" {
		t.Errorf("status shows %+v", p)
	}
	h.A.Until("the server says of the pool what status says", func() bool {
		text, err := json.Marshal(h.A.StatusOfServer()["pool"])
		hosttest.Must(t, err)
		var told factory.PoolStatus
		hosttest.Must(t, json.Unmarshal(text, &told))
		now := h.Pool(h.A)
		told.At = now.At
		return len(told.Roles) != 0 && reflect.DeepEqual(told, now)
	})
	called, answered := h.Entries(engine.OpPoolCalled), h.Entries(engine.OpPoolAnswered)
	if len(called) != 3 || len(answered) != 3 {
		t.Fatalf("the ledger has %+v and %+v", called, answered)
	}
	for i, a := range answered {
		role := strings.TrimPrefix(want[i], "start ")
		if a.PoolCall != called[i].PoolCall || a.Role != role || a.Verdict != engine.Passed || a.Answer != fmt.Sprintf("started %s-new%d", role, i+1) || !strings.Contains(a.Reason, "a machine that can run "+role) {
			t.Errorf("start %d is in the ledger as %+v", i+1, a)
		}
	}
	for _, e := range h.A.Events0() {
		if strings.Contains(e.Evidence, "a-value-of-one-4801") {
			t.Error("the ledger holds the secret")
		}
	}
	h.OpenItem("sto_1", "sto_2", "sto_3", "sto_4")

	h = hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "1h", "", "", "lead", "builder")
	h.Has("roles", `{"orchestrator":{"fewest":0,"most":1}}`)
	h.A.Put(map[string]string{"workflows/rules.toml": strings.NewReplacer("orchestrator = []", "lead = [\"heavy\"]", "\ntester = [\"heavy\"]", "").Replace(hosttest.RoleTables) + "[[workflows.rule]]\nworkflow = \"small\"\n"})
	h.A.Keeps("a-value-of-one-4801")
	h.Busy("sto_1")
	h.A.RaiseAs("sto_heavy", "child", "heavy")
	h.Shows(share.PoolRole{Role: "orchestrator", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 1})
	h.Calls("start orchestrator")
	if called := h.Entries(engine.OpPoolCalled); len(called) != 1 || called[0].Reason != "1 item waits for a machine that can run lead" {
		t.Errorf("for a pool that says orchestrator the ledger has %+v", called)
	}
}

func TestAMachineOnItsWayCountsForOneWaitingItem(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(2, "1h", "", "", "orchestrator", "builder")
	s.OnlyWorks(h.A, 2, "builder-new1")
	h.Hosts[1].Stop()
	h.A.Until("the other machine has ended", func() bool {
		return slices.ContainsFunc(h.A.Role.Known(), func(o cloud.Host) bool {
			said, _ := factory.Offered(o)
			return o.ID == 2 && said.Stops && !share.Serves(o)
		})
	})
	h.A.Keeps("a-value-of-one-4802")
	h.Busy("sto_1")
	h.A.RaiseAt("sto_2")
	h.Shows(share.PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.StaysSo("start builder")
	h.A.RaiseAt("sto_3")
	h.Shows(share.PoolRole{Role: "builder", Waiting: 2, There: 2, Coming: 2, Wanted: 2, Most: 2})
	h.StaysSo("start builder", "start builder")
	h.OpenItem("sto_1", "sto_2", "sto_3")
}

func TestNoMachineIsStartedForWorkThatWaitsForSomethingElse(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 5
	h := s.Hires(2, "1h", "secrets = [\"TWO\"]\n[parallel]\nlimit = 2\n", "[depends]\ntag = \"after\"\nmet_by = [\"last\"]\n", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	h.Has("machines", "builder-1 builder\n")
	h.A.Keeps("a-value-of-one-4803")
	h.Busy("sto_1")
	h.A.RaiseAs("sto_asks", "child", "asks")
	h.A.RaiseAs("sto_sealed", "child", "sealed")
	h.A.Waits("sto_sealed", "it has not got secret TWO")
	hosttest.Must(t, h.A.Book.Create("sto_2", engine.Created{Title: "after another", Repository: "child", Tags: []string{"after:sto_1"}}, hosttest.Ann))
	h.NothingWaits()
	h.Busy("sto_3")
	h.A.RaiseAt("sto_4")
	h.A.Lists("sto_4", func(s work.Status) []factory.Line { return s.Places }, "the factory works on 2 of 2 items")
	h.NothingWaits()
	h.OpenItem("sto_1", "sto_2", "sto_3", "sto_4")
}

func TestNoMachineIsStartedWhileOneWithTheRoleIsNotReadyYet(t *testing.T) {
	testutil.Beside(t)
	const fetches = "the applied commit is not here yet"
	builds := factory.Offer{Items: 1, Cannot: fetches, CanRun: []string{"builder"}}
	with := func(change func(*factory.Offer)) factory.Offer {
		o := builds
		change(&o)
		return o
	}
	for what, c := range map[string]struct {
		says   factory.Offer
		since  time.Duration
		host   func(*cloud.Host)
		beside map[string]factory.Offer
		want   string
	}{
		"it has just said that it cannot work": {says: builds},
		"it has said so for longer than idle":  {says: builds, since: 2 * time.Hour, want: "start builder"},
		"it has another role":                  {says: with(func(o *factory.Offer) { o.CanRun = []string{"tester"} }), want: "start builder"},
		"it is gone":                           {says: builds, host: func(h *cloud.Host) { h.Gone = true }, want: "start builder"},
		"it only watches":                      {says: builds, host: func(h *cloud.Host) { h.Does = staff.Watch }, want: "start builder"},
		"its serve has ended":                  {says: with(func(o *factory.Offer) { o.Stops = true }), want: "start builder"},
		"another with the role is full":        {says: builds, beside: map[string]factory.Offer{"builder-2": {Items: 1, Full: "pressed", CanRun: []string{"builder"}}}, want: "start builder"},
	} {
		w := hosttest.NewSmall(t)
		w.Edit(factory.ConfigFile, "[machine]", "[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]")
		w.Put(map[string]string{
			factory.MachinesFile:   "max_stories = 2\n[machines.nut]\ncan_run = [\"orchestrator\"]\n",
			"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\ntester = []\n[[workflows.rule]]\nworkflow = \"small\"\n",
		})
		w.Begun.CanRun = []string{"orchestrator"}
		w.ReadyItems(1)
		machines := map[string]factory.Offer{"a-runner": {Items: 1, Has: []string{factory.SecretOf("ONE")}, CanRun: []string{"tester"}}, "builder-1": c.says}
		maps.Copy(machines, c.beside)
		w.JoinedBy(machines)
		hosts := w.Role.Known()
		hosts[2].Serves = false
		if c.host != nil {
			c.host(&hosts[2])
		}
		w.Role.Know(hosts)
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts}
		}))
		config, err := w.Config(t.Context())
		hosttest.Must(t, err)

		now, none, most, used := time.Now(), 0, 2, ""
		w.Hiring.Begins(true, 1)
		w.Hiring.List, w.Hiring.Listed = &factory.PoolList{Roles: map[string]factory.Span{"builder": {Fewest: &none, Most: &most}}, Used: &used}, now
		if !c.says.Stops {
			w.Hiring.List.Machines = []factory.PoolMachine{{Name: "builder-1", Role: "builder"}}
		}
		w.SeesIdle(config, now.Add(-c.since))
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		for _, a := range due {
			who, why, full := w.Assign(t.Context(), a)
			w.NotesMachineless(t.Context(), a, who, why, full)
		}
		got := ""
		ask, status := w.LeadsPool(config, now)
		if ask != nil {
			got = ask.String()
		}
		if got != c.want || status.Why != "" {
			t.Errorf("%s: the command is asked to %q, and not to %q: %+v", what, got, c.want, status)
		}
	}
}

func TestWorkWhoseAgentIsAtItsLimitWaitsForNoMachine(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(1, "1h", "", "", "orchestrator", "builder")
	h.A.Put(map[string]string{factory.AgentsFile: hosttest.Coder, "skills/do.md": "Do it.\n", "workflows/asks.toml": fmt.Sprintf(hosttest.OnlyFirst, "asks", "agent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]")})
	h.A.Keeps("a-value-of-one-4811")
	h.Busy("sto_1")
	h.A.RaiseAs("sto_2", "child", "asks")
	h.Shows(share.PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	account := engine.AtMachine{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}}
	hosttest.Must(t, h.A.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: account, Until: time.Now().Add(time.Hour), Named: true}, factory.Satelle))
	h.Shows(share.PoolRole{Role: "builder", There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.A.RaiseAt("sto_3")
	h.Shows(share.PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.StaysSo("start builder")
	h.OpenItem("sto_1", "sto_3")
}

func TestAMachineWithoutWorkIsGivenNothingNewAndThenStoppedDownToTheFewest(t *testing.T) {
	testutil.OnTheRealClock(t, "it needs a real process: the script of the pool is held while the lead gives out work")
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(3, "4s", "", "", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	s.OnlyWorks(h.A, 3, "builder-2")
	h.Has("roles", `{"builder":{"fewest":1,"most":1}}`)
	h.Has("machines", "builder-1 builder\nbuilder-2 builder\n")
	h.Has("holds-stop", "")
	h.A.Keeps("a-value-of-one-4804")
	h.A.Until("one of them is to be stopped", func() bool { return len(h.Changes()) == 1 })
	first, name, other := h.Hosts[1], "builder-1", "host 3"
	if h.Changes()[0] == "stop builder-2" {
		first, name, other = h.Hosts[2], "builder-2", "host 2"
	}
	h.Calls("stop " + name)
	h.A.Until("status names the stop", func() bool { return h.Pool(h.A).Call == "stop "+name })
	h.Busy("sto_1")
	if who := h.A.Runs("sto_1"); who != other {
		t.Errorf("while %s is stopped the story was given to %s", name, who)
	}
	h.A.RaiseAt("sto_2")
	h.A.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, share.NothingMore)
	h.HasNot("holds-stop")
	h.A.Until("the stop is answered", func() bool { return len(h.Entries(engine.OpPoolAnswered)) == 1 })
	first.Stop()
	if a := h.Entries(engine.OpPoolAnswered)[0]; a.Machine != name || a.Verdict != engine.Passed || a.Answer != "stopped "+name || a.Reason != "it had no work for 4s" {
		t.Errorf("the stop is in the ledger as %+v", a)
	}
	h.OpenItem("sto_1", "sto_2")
	h.A.Until("the stories end", func() bool { return h.A.Ended("sto_1") && h.A.Ended("sto_2") })
	if got := h.A.Did("sto_2", engine.OpStarted); len(got) != 1 || got[0].Worker != other {
		t.Errorf("the second story was given out as %+v", got)
	}
	h.IdleFor(other, 4*time.Second)
	h.StaysSo("stop " + name)
}

func TestAMachineWithWorkThePrimeAndOneThatTheListLacksAreNotStopped(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(3, "2s", "", "", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	s.OnlyWorks(h.A, 3, "of-a-person")
	h.Busy("sto_1")
	h.Busy("sto_2")
	works, rests := "sto_1", "sto_2"
	if h.A.Runs("sto_1") != "host 2" {
		works, rests = rests, works
	}
	h.OpenItem(rests)
	h.Has("machines", h.A.FullName()+" builder\nbuilder-1 builder\n")
	h.A.Keeps("a-value-of-one-4805")
	h.Shows(share.PoolRole{Role: "builder", There: 2, Wanted: 2, Most: 2})
	h.IdleFor("host 3", 2*time.Second)
	h.IdleFor("host 1", 2*time.Second)
	h.StaysSo()
	h.OpenItem(works)

	type holding struct {
		does  func(*hosttest.Trial, *factory.Offer)
		idle  bool
		prime bool
		says  string
	}
	cases := map[string]holding{
		"a result that is not sent": {does: func(_ *hosttest.Trial, o *factory.Offer) { o.Drains = []string{"sto_7"} }, says: "it has work"},
		"a record that is not sent": {does: func(_ *hosttest.Trial, o *factory.Offer) { o.Unsent = "story sto_7" }, says: "it has work"},
		"a check":                   {does: func(w *hosttest.Trial, _ *factory.Offer) { w.Share.Leases = []cloud.Lease{{ID: 1, Host: 2}} }, says: "it has work"},
		"the lead":                  {does: func(*hosttest.Trial, *factory.Offer) {}, idle: true, prime: true, says: "it is prime"},
		"nothing":                   {does: func(*hosttest.Trial, *factory.Offer) {}, idle: true},
	}
	check := func(act, what string, c holding) {
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		var o factory.Offer
		c.does(w, &o)
		w.JoinedBy(map[string]factory.Offer{"builder-1": o})
		if c.prime {
			hosts := slices.Clone(w.Role.Known())
			hosts[1].Prime = true
			w.Role.Know(hosts)
		}
		config, err := w.Config(t.Context())
		hosttest.Must(t, err)
		w.Hiring.Begins(true, 1)
		now := time.Now()
		w.SeesIdle(config, now)
		if _, idle := w.Hiring.Idle["host 2"]; idle != c.idle {
			t.Errorf("with %s the machine counts as idle: %v", what, idle)
		}
		hosttest.Must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: act, Role: "builder", Machine: "builder-1", Worker: "host 2", Host: "host 1"}, factory.Satelle))
		var open *engine.OpenPoolCall
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		ask := w.CallOpen(config, open, "", time.Hour, now)
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		if handed := ask != nil; handed != (c.says == "") || handed != (open != nil) {
			t.Errorf("with %s the %s is handed on: %v, and open: %v", what, act, handed, open != nil)
		}
		events, err := w.Store.Read(0)
		hosttest.Must(t, err)
		if last := events[len(events)-1]; c.says != "" && !strings.Contains(last.Evidence, "not called: "+c.says) {
			t.Errorf("with %s the %s ends in the ledger as %+v", what, act, last)
		}
	}
	for what, c := range cases {
		check(engine.PoolStop, what, c)
		check(engine.PoolReplace, what, c)
	}
}

func TestTheCommandRunsOnceAtATimeWhereItsSecretCanBeRead(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(2, "1h", "", "")
	a, b := h.A, h.Hosts[1]
	h.Busy("sto_1")
	h.Busy("sto_2")
	a.RaiseAt("sto_3")
	a.Until("status says that no machine can read the secret", func() bool {
		return strings.Contains(h.Pool(a).Why, "no machine that serves can read secret ONE")
	})
	h.StaysSo()
	if got := h.Lines("calls"); len(got) != 0 {
		t.Errorf("without the secret the command was asked to %q", got)
	}
	if found := a.WithoutONE(); found.ID == 0 || len(found.Machines) != 0 {
		t.Errorf("while no machine reads the secret of the pool the action is %+v", found)
	}
	h.Has("holds-start", "")
	b.Keeps("a-value-of-one-4806")
	a.Until("the action ends once one machine reads it", func() bool { return a.WithoutONE().ID == 0 })
	if !a.Able.Misses(factory.SecretOf("ONE")) {
		t.Error("the prime reads the secret too, so nothing shows that one machine is enough")
	}
	h.Calls("start builder")
	b.Until("the other machine shows the call too", func() bool { return h.Pool(b).Call == "start builder" })
	hosttest.Must(t, a.Moves(cloud.NameOf(a.Role.Known(), 2), time.Minute))
	moved := time.Now()
	b.Until("the new prime sees the open call", func() bool {
		_, may := b.Role.May()
		p := h.Pool(b)
		return may && p.Call == "start builder" && p.At.After(moved)
	})
	h.HasNot("holds-start")
	h.A = b
	b.Until("the start is answered", func() bool { return len(h.Entries(engine.OpPoolAnswered)) == 1 })
	if got := h.Entries(engine.OpPoolAnswered)[0]; got.Verdict != engine.Passed || got.Answer != "started builder-new1" {
		t.Errorf("after the prime changed the start is in the ledger as %+v", got)
	}
	h.Shows(share.PoolRole{Role: "builder", Waiting: 1, There: 1, Coming: 1, Wanted: 1, Most: 2})
	h.StaysSo("start builder")
	if got := h.Lines("overlaps"); len(got) != 0 {
		t.Errorf("these calls ran beside another: %q", got)
	}
	for _, at := range h.Lines("where") {
		if at != b.Root {
			t.Errorf("the command ran in %s, where its secret cannot be read", at)
		}
	}
	h.OpenItem("sto_1", "sto_2", "sto_3")
}

func TestANewPrimeWaitsForWhatTheOneBeforeMayStillHaveAskedFor(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct{ act, says, ledger, then string }{
		"it ran the stop":             {engine.PoolStop, "said", "stopped builder-1", ""},
		"it never had the stop":       {engine.PoolStop, "follows", "not called: it is not heard", ""},
		"it is not heard any more":    {engine.PoolStop, "nothing", "did not answer in", ""},
		"it ran the replacement":      {engine.PoolReplace, "said", "stopped builder-1", ""},
		"it never had it":             {engine.PoolReplace, "follows", "not called: it is not heard", ""},
		"it is lost with what it ran": {engine.PoolReplace, "nothing", "did not answer in", "list"},
	} {
		w := hosttest.NewSmall(t)
		w.Edit(factory.ConfigFile, "[machine]", "[secrets.ONE]\ncommand = \"small\"\n[pool]\ncommand = \"small\"\nsecret = \"ONE\"\nidle = \"1h\"\n[machine]")
		w.Put(map[string]string{"workflows/roles.toml": "[can_run.roles]\nbuilder = [\"small\"]\n"})
		w.Hiring.Begins(true, 2)
		hears := func(o factory.PoolOffer) {
			t.Helper()
			w.JoinedBy(map[string]factory.Offer{"a-runner": {Items: 1, Has: []string{factory.SecretOf("ONE")}, Pool: &o}, "builder-1": {Items: 1}})
			hosts := w.Role.Known()
			hosts[2].Serves = false
			hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
				return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts}
			}))
		}
		config, err := w.Config(t.Context())
		hosttest.Must(t, err)
		now := time.Now()
		asks := func(at time.Time, want string) {
			t.Helper()
			got := ""
			if ask, _ := w.LeadsPool(config, at); ask != nil {
				got = ask.String()
			}
			if got != want {
				t.Errorf("%s: the new prime asks to %q, and not to %q", name, got, want)
			}
		}
		hosttest.Must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: c.act, Role: "builder", Machine: "builder-1", Worker: "host 3", Host: "host 2"}, factory.Satelle))
		hears(factory.PoolOffer{Led: "the one before"})
		asks(now, "")
		switch c.says {
		case "said":
			hears(factory.PoolOffer{Led: "the one before", Runs: "one"})
			asks(now, c.act+" builder-1")
			hears(factory.PoolOffer{Led: w.Hiring.Led, Said: &factory.PoolSaid{ID: "one", Verdict: engine.Passed, Text: "stopped builder-1"}})
			asks(now, "list")
		case "follows":
			hears(factory.PoolOffer{Led: w.Hiring.Led})
			asks(now, "list")
		default:
			asks(now.Add(time.Hour), c.then)
		}
		events, err := w.Store.Read(0)
		hosttest.Must(t, err)
		if last := events[len(events)-1]; last.Operation != engine.OpPoolAnswered || !strings.Contains(last.Evidence, c.ledger) {
			t.Errorf("%s: the ledger ends with %+v, and not with %q", name, last, c.ledger)
		}

		w.Hiring.Begins(true, 3)
		hears(factory.PoolOffer{Led: "the one before"})
		asks(now, "")
		hears(factory.PoolOffer{Led: w.Hiring.Led})
		asks(now, "list")
	}
}

func TestARefusedStartIsShownAndTriedAgainAfterAPauseThatGrows(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "1h", "", "", "orchestrator", "builder")
	h.Has("refuses-start", "the limit of the day is reached\n")
	h.A.Keeps("a-value-of-one-4807")
	h.Busy("sto_1")
	h.A.RaiseAt("sto_2")
	h.A.Until("status shows the reason and the next try", func() bool {
		f := h.Pool(h.A).Failure
		return f != nil && f.Call == "start builder" && strings.Contains(f.Why, "the limit of the day is reached") && f.Next.After(time.Now())
	})
	h.A.Until("it was tried three times", func() bool { return len(h.Changes()) >= 3 })
	h.HasNot("refuses-start")
	var at []time.Time
	for _, e := range h.A.Events0() {
		if e.Operation == engine.OpPoolCalled {
			when, err := time.Parse(time.RFC3339Nano, e.At)
			hosttest.Must(t, err)
			at = append(at, when)
		}
	}
	if first, second := at[1].Sub(at[0]), at[2].Sub(at[1]); first < factory.Again || second < 2*factory.Again {
		t.Errorf("the pauses were %s and %s", first, second)
	}
	h.A.Until("it starts one once it can, and the failure is gone", func() bool {
		return h.Row("builder").There == 1 && h.Pool(h.A).Failure == nil
	})
	h.OpenItem("sto_1", "sto_2")
}

func TestNothingIsStartedOrStoppedWhenWhatWaitsOrIsIdleIsNotKnown(t *testing.T) {
	testutil.Beside(t)
	known := []string{"builder", "lead", "tester"}
	for text, want := range map[string]string{
		"started": "is not the JSON object",
		`{"roles":{"lead":{"fewest":0,"most":1},"orchestrator":{"fewest":0,"most":1}},"machines":[],"used":""}`: "names role lead twice, as lead and as orchestrator",
		`{"roles":{},"machines":[]}`:                                                                                                         "lacks roles, machines or used",
		`{"roles":{"cook":{"fewest":0,"most":1}},"machines":[],"used":""}`:                                                                   `role "cook"`,
		`{"roles":{"builder":{"most":1}},"machines":[],"used":""}`:                                                                           "does not say the fewest",
		`{"roles":{"builder":{"fewest":2,"most":1}},"machines":[],"used":""}`:                                                                "not above the most",
		`{"roles":{"builder":{"fewest":-1,"most":1}},"machines":[],"used":""}`:                                                               "at least 0",
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"name":"one","role":"tester"}],"used":""}`:                                  `role "tester"`,
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"role":"builder"}],"used":""}`:                                              "without a name",
		`{"roles":{"builder":{"fewest":0,"most":1}},"machines":[{"name":"one","role":"builder"},{"name":"one","role":"builder"}],"used":""}`: "names machine one twice",
	} {
		if _, err := share.ReadList(text, known); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the list %s is judged as %v, and not as %q", text, err, want)
		}
	}

	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(3, "2s", "", "", "orchestrator")
	a, b := h.A, h.Hosts[1]
	s.OnlyWorks(a, 2, "builder-1")
	s.OnlyWorks(a, 3, "builder-2")
	h.Has("roles", `{"cook":{"fewest":0,"most":2}}`)
	h.Has("machines", "builder-1 builder\n")
	h.Busy("sto_1")
	h.Busy("sto_2")
	a.RaiseAt("sto_3")
	a.Keeps("a-value-of-one-4808")
	a.Until("status says what is wrong with the list", func() bool { f := h.Pool(a).Failure; return f != nil && strings.Contains(f.Why, `role "cook"`) })
	h.StaysSo()

	lost := b
	if a.Runs("sto_1") == "host 3" {
		h.OpenItem("sto_1")
	} else {
		h.OpenItem("sto_2")
	}
	lost.CutOff()
	s.Silent(time.Minute, 2)
	a.KeepsWorkOf(2, time.Minute)
	h.Has("roles", `{"builder":{"fewest":0,"most":1}}`)
	a.Until("status names the machine that is lost", func() bool { return slices.Equal(h.Pool(a).Lost, []string{"builder-1"}) })
	h.StaysSo()
	lost.Cut.Store(false)
	a.Until("it is heard again", func() bool { return len(h.Pool(a).Lost) == 0 })

	h.OpenItem("sto_1", "sto_2", "sto_3")

	for want, silent := range map[string]bool{"not called: the server does not answer": false, "not called: it is not heard": true} {
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		w.JoinedBy(map[string]factory.Offer{"builder-1": {}})
		cannot := "the server does not answer"
		if silent {
			cannot = ""
			w.Role.Know(w.Role.Known()[:1])
		}
		c, err := w.Config(t.Context())
		hosttest.Must(t, err)
		w.Hiring.Begins(true, 1)
		hosttest.Must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: engine.PoolStop, Role: "builder", Machine: "builder-1", Worker: "host 2", Host: "host 1"}, factory.Satelle))
		var open *engine.OpenPoolCall
		w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
		if ask := w.CallOpen(c, open, cannot, time.Hour, time.Now()); ask != nil {
			t.Errorf("a stop is handed on as %+v, and not %s", ask, want)
		}
		events, err := w.Store.Read(0)
		hosttest.Must(t, err)
		if last := events[len(events)-1]; last.Operation != engine.OpPoolAnswered || !strings.Contains(last.Evidence, want) {
			t.Errorf("the ledger ends with %+v, and not with %q", last, want)
		}
	}

	w := hosttest.NewSmall(t)
	w.Role.Know([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, {ID: 2, Machine: "one", Serves: true}, {ID: 3, Machine: "one", Serves: true}})
	w.Hiring.Begins(true, 1)
	none, one := 0, 1
	list := factory.PoolList{Roles: map[string]factory.Span{"builder": {Fewest: &none, Most: &one}}, Machines: []factory.PoolMachine{{Name: "one", Role: "builder"}}}
	if _, _, why := w.HiredIn(list, 1, time.Now()); why != "two machines that serve are called one" {
		t.Errorf("with one name twice it says %q", why)
	}
}

func TestNoMachineIsStartedWhileTheServerDoesNotAnswer(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "1h", "", "", "orchestrator", "builder")
	h.Has("holds-list", "")
	h.A.Keeps("a-value-of-one-4812")
	h.Busy("sto_1")
	h.A.RaiseAt("sto_2")
	h.A.Until("the list is asked for", func() bool { return len(h.Lines("calls")) == 1 })
	h.A.CutOff()
	h.HasNot("holds-list")
	h.A.Until("a machine is due and status says that the server does not answer", func() bool {
		row := h.Row("builder")
		return row.Wanted > row.There && h.Pool(h.A).Why == "the server does not answer"
	})
	h.StaysSo()
	h.A.Cut.Store(false)
	h.Calls("start builder")
	h.OpenItem("sto_1", "sto_2")
}

func TestNothingIsAddedToTheLedgerWhileNothingIsDue(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "1h", "", "")
	h.Has("refuses-list", "it cannot be reached\n")
	h.A.Keeps("a-value-of-one-4809")
	h.A.Until("the list failed twice", func() bool { return len(h.Lines("calls")) >= 2 })
	h.HasNot("refuses-list")
	h.Shows(share.PoolRole{Role: "builder", Most: 2})
	h.StaysSo()
	if n := slices.IndexFunc(h.A.Events0(), func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "pool.") }); n >= 0 {
		t.Errorf("the ledger has %+v", h.A.Events0()[n])
	}
}

func TestAMachineThatNeverJoinedIsStoppedAfterTheIdleTime(t *testing.T) {
	testutil.Beside(t)
	h := hosttest.NewSite(t, cloudtest.Migrated(t)).Hires(1, "5s", "", "", "orchestrator", "builder")
	h.A.Keeps("a-value-of-one-4810")
	h.Busy("sto_1")
	h.A.RaiseAt("sto_2")
	h.A.Until("it is stopped and another is started", func() bool { return len(h.Changes()) >= 3 })
	if got, want := h.Changes()[:3], []string{"start builder", "stop builder-new1", "start builder"}; !slices.Equal(got, want) {
		t.Errorf("the command was asked to %q, and not %q", got, want)
	}
	if got := h.Entries(engine.OpPoolAnswered)[1]; got.Reason != "it did not join in 5s" {
		t.Errorf("the stop is in the ledger as %+v", got)
	}
	h.OpenItem("sto_1", "sto_2")
}

func TestAMachineThatJoinsWhileItIsStoppedIsGivenNothing(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.JoinedBy(map[string]factory.Offer{"builder-1": {}, "builder-2": {}})
	hosttest.Must(t, w.Book.CallsPool(engine.PoolCall{ID: "one", Act: engine.PoolStop, Role: "builder", Machine: "builder-1", Host: "host 1", Reason: "it did not join in 5s"}, factory.Satelle))
	for _, h := range w.Role.Known() {
		if is := w.IsStopped(h); is != (h.Machine == "builder-1") {
			t.Errorf("%s counts as being stopped: %v", h.Machine, is)
		}
	}
}

func TestMachinesOfAPoolAreReplacedOneAfterAnotherWhenThePrimeTakesANewerRelease(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Items = 2
	h := s.Hires(4, "1h", "", "", "orchestrator")
	for id, name := range map[int64]string{2: "builder-1", 3: "builder-2", 4: "of-a-person"} {
		s.OnlyWorks(h.A, id, name)
	}
	prime := h.A.FullName()
	h.RunsRelease("2.3.1")
	h.Has("roles", `{"builder":{"fewest":3,"most":3}}`)
	h.Has("machines", prime+" builder its image is old\nbuilder-1 builder\nbuilder-2 builder\n")
	on, all := map[string][]string{}, []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5", "sto_6"}
	for _, id := range all {
		h.Busy(id)
	}
	h.A.Until("each machine works on two stories", func() bool {
		clear(on)
		for _, id := range all {
			who := h.A.Runs(id)
			on[who] = append(on[who], id)
		}
		return len(on["host 2"]) == 2 && len(on["host 3"]) == 2
	})
	first, second := on["host 2"], on["host 3"]
	h.A.Keeps("a-value-of-one-4813")
	h.JoinedAs(prime, "builder-1", "builder-2")
	h.HearsAnew("builder-1", "builder-2")
	h.RunsRelease("2.3.2")
	h.IsAtItsTurn("builder-1", false, prime, "builder-2")
	h.OpenItem(first[0])
	h.A.RaiseAt("sto_7")
	h.A.Lists("sto_7", func(s work.Status) []factory.Line { return s.Places }, share.NothingLast)
	h.StaysSo()
	h.OpenItem(first[1])
	h.Calls("replace builder-1")
	h.IsAtItsTurn("builder-1", true, prime, "builder-2")
	h.Hosts[1].Stop()
	h.OpenItem(second[0])
	h.A.Until("the next one is given work as before", func() bool { return h.A.Runs("sto_7") == "host 3" })
	h.StaysSo("replace builder-1")

	h.Joins()
	s.OnlyWorks(h.A, 5, "builder-1-next")
	h.IsAtItsTurn("builder-2", false, prime)
	h.StaysSo("replace builder-1")
	h.OpenItem(second[1], "sto_7")
	h.Calls("replace builder-1", "replace builder-2")
	h.IsAtItsTurn("builder-2", true, prime)
	h.StaysSo("replace builder-1", "replace builder-2")
	for i, a := range h.Entries(engine.OpPoolAnswered) {
		if name := fmt.Sprintf("builder-%d", i+1); a.Act != engine.PoolReplace || a.Machine != name || a.Verdict != engine.Passed || a.Reason != "the lead runs 2.3.2, and ran 2.3.1 when it joined" {
			t.Errorf("the replacement of %s is in the ledger as %+v", name, a)
		}
	}
	h.OpenItem(all...)
}

func TestNoFurtherMachineIsReplacedWhileTheNewOneHasNotJoinedAndOneLimitSaysSo(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(3, "5s", "", "", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	s.OnlyWorks(h.A, 3, "builder-2")
	h.Has("roles", `{"builder":{"fewest":2,"most":2}}`)
	h.Has("machines", "builder-1 builder its image is old\nbuilder-2 builder its sign-in has ended\n")
	h.A.Keeps("a-value-of-one-4814")
	h.Calls("replace builder-1")
	h.Hosts[1].Stop()
	h.A.Until("a limit names it", func() bool { return len(h.Limits()) != 0 })
	if got := h.Limits(); len(got) != 1 || got[0].Kind != engine.KindLimit || got[0].Whose() != engine.ForOrchestrator || got[0].Title != "pool: builder-1-next has not joined" {
		t.Errorf("the limits are %+v", got)
	}
	for _, e := range h.A.Events0() {
		if e.Operation == engine.OpTroubleRaised && strings.Contains(e.Evidence, "builder-1-next") {
			at, err := time.Parse(time.RFC3339Nano, e.At)
			hosttest.Must(t, err)
			if early := at.Sub(h.Limits()[0].Since); early < 5*time.Second {
				t.Errorf("the limit is there %s after the replacement", early)
			}
		}
	}
	h.StaysSo("replace builder-1")
	h.Joins()
	s.OnlyWorks(h.A, 4, "builder-1-next")
	h.A.Until("the limit has ended", func() bool { return len(h.Limits()) == 0 })
	h.Calls("replace builder-1", "replace builder-2")
	if got := h.Entries(engine.OpPoolCalled)[1]; got.Reason != "its sign-in has ended" {
		t.Errorf("the second replacement is in the ledger as %+v", got)
	}
}

func TestAnIdleMachineThatIsDueIsStoppedAndNotReplaced(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(2, "4s", "", "", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	h.Has("machines", "builder-1 builder its image is old\n")
	h.A.Keeps("a-value-of-one-4815")
	h.IsAtItsTurn("builder-1", false)
	h.Calls("stop builder-1")
	h.Hosts[1].Stop()
	h.StaysSo("stop builder-1")
}

func TestWithoutFollowingThePrimeOnlyMachinesThatTheListNamesAreReplaced(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(2, "1h", "", "", "orchestrator")
	h.A.Put(map[string]string{factory.ConfigFile: hosttest.Read(t, h.A.Root, filepath.Join(factory.Folder, factory.ConfigFile)) + "follow_prime = false\n"})
	s.OnlyWorks(h.A, 2, "builder-1")
	h.RunsRelease("2.3.1")
	h.Has("roles", `{"builder":{"fewest":1,"most":1}}`)
	h.Has("machines", "builder-1 builder\n")
	h.A.Keeps("a-value-of-one-4816")
	h.JoinedAs("builder-1")
	h.RunsRelease("2.3.2")
	h.StaysSo()
	if p := h.Pool(h.A); p.Replaces != nil || len(p.Due) != 0 {
		t.Errorf("status shows %+v", p)
	}
	h.Has("machines", "builder-1 builder its sign-in has ended\n")
	h.Calls("replace builder-1")
}

func TestARefusedReplacementLeavesTheMachineAtWorkAndHoldsNoStartBack(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	h := s.Hires(2, "1h", "", "", "orchestrator")
	s.OnlyWorks(h.A, 2, "builder-1")
	h.Has("roles", `{"builder":{"fewest":1,"most":2}}`)
	h.Has("machines", "builder-1 builder its image is old\n")
	h.Has("refuses-replace", "the limit of the day is reached\n")
	h.A.Keeps("a-value-of-one-4817")
	h.A.Until("status says why", func() bool {
		f := h.Pool(h.A).Failure
		return f != nil && f.Call == "replace builder-1" && strings.Contains(f.Why, "the limit of the day is reached")
	})
	h.Busy("sto_1")
	if who := h.A.Runs("sto_1"); who != "host 2" {
		t.Errorf("the story was given to %s", who)
	}
	h.A.RaiseAt("sto_2")
	h.A.Until("another machine is started", func() bool { return slices.Contains(h.Changes(), "start builder") })
	h.Has("machines", "builder-1 builder\n")
	h.OpenItem("sto_1", "sto_2")
}

func TestAMachineSaysWhenItHoldsSomethingThatWasNotSent(t *testing.T) {
	testutil.Beside(t)
	puts := func(w *hosttest.Trial, kind, name, text string) string {
		hosttest.Must(t, os.MkdirAll(w.Runtime(kind), 0o700))
		hosttest.Write(t, w.Runtime(kind, name+".json"), text)
		return w.Runtime(kind, name+".json")
	}
	cases := map[string]func(w *hosttest.Trial) (want string){
		"nothing": func(*hosttest.Trial) string { return "" },
		"a commit": func(w *hosttest.Trial) string {
			p := w.Story("sto_1", "child")
			hosttest.Must(t, w.SetJoined(func(j *factory.Membership) *factory.Membership { j.Sent, _ = w.Store.Last(); return j }))
			hosttest.Git(t, w.Child, "remote", "add", "origin", filepath.Join(t.TempDir(), "nowhere.git"))
			if err := w.Factory.Brings(t.Context(), p, p.Commit(t.Context(), "HEAD")); err == nil {
				t.Error("the push did not fail")
			}
			return "the commits of sto_1 at the git remote of repository child: "
		},
		"an event": func(w *hosttest.Trial) string {
			hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
			return " of the ledger"
		},
		"a story": func(w *hosttest.Trial) string {
			puts(w, "kept", "sto_9", `{"ID":"sto_9"}`)
			return "story sto_9"
		},
		"a refusal and one that cannot be read": func(w *hosttest.Trial) string {
			puts(w, "refused", "one", `{"ID":"one","By":"ann","Act":"apply","Reason":"no"}`)
			return puts(w, "refused", "another", "{")
		},
	}
	for _, kind := range []string{"refused", "given", "exceptions", "kept"} {
		cases["a file of "+kind+" that cannot be read"] = func(w *hosttest.Trial) string { return puts(w, kind, "one", "{") }
	}
	for name, does := range cases {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			last, err := w.Store.Last()
			hosttest.Must(t, err)
			hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
				return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Sent: last}
			}))
			want := does(w)
			o := w.Offer(t.Context()).Said()
			if (o.Unsent == "") != (want == "") || !strings.Contains(o.Unsent, want) {
				t.Errorf("it says %q, and not %q", o.Unsent, want)
			}
			if told := len(o.Refused) == 1; told != (name == "a refusal and one that cannot be read") {
				t.Errorf("it tells the refusals %+v", o.Refused)
			}
		})
	}
}

func TestTheNumbersOfAPoolFollowFromWhatWaitsAndWhatIsThere(t *testing.T) {
	testutil.Beside(t)
	now := time.Now()
	long, short := now.Add(-time.Hour), now.Add(-time.Second)
	roles := func(numbers map[string][2]int) factory.PoolList {
		l := factory.PoolList{Roles: map[string]factory.Span{}}
		for role, n := range numbers {
			l.Roles[role] = factory.Span{Fewest: &n[0], Most: &n[1]}
		}
		return l
	}
	of := func(name string, stands share.Stands, stays bool, since time.Time) share.Hired {
		return share.Hired{Name: name, Role: "builder", Worker: "host of " + name, Stands: stands, Stays: stays, Since: since, Heard: true}
	}
	turns := func(since time.Time) share.Hired {
		m := of("one", share.JoinedNow, false, since)
		m.Due, m.Turn = "its image is old", true
		return m
	}
	unheard := turns(long)
	unheard.Heard = false
	builder := share.Need{Roles: []string{"builder"}}
	either := share.Need{Roles: []string{"builder", "tester"}}
	fits := share.Need{Roles: []string{"builder"}, Fits: []string{"one"}}
	four := map[string][2]int{"builder": {0, 4}}
	for what, c := range map[string]struct {
		numbers map[string][2]int
		all     []share.Hired
		needs   []share.Need
		want    map[string][3]int
		due     string
	}{
		"nothing":                          {four, nil, nil, map[string][3]int{"builder": {0, 0, 0}}, ""},
		"one waits":                        {four, nil, []share.Need{builder}, map[string][3]int{"builder": {1, 0, 1}}, "start builder"},
		"more wait than may be there":      {map[string][2]int{"builder": {0, 1}}, nil, []share.Need{builder, builder}, map[string][3]int{"builder": {2, 0, 1}}, "start builder"},
		"the first role is at its most":    {map[string][2]int{"builder": {0, 1}, "tester": {0, 1}}, []share.Hired{of("one", share.JoinedNow, false, time.Time{})}, []share.Need{either}, map[string][3]int{"builder": {0, 1, 1}, "tester": {1, 0, 1}}, "start tester"},
		"fewer than the fewest":            {map[string][2]int{"builder": {1, 4}}, nil, nil, map[string][3]int{"builder": {0, 0, 1}}, "start builder"},
		"one is on its way":                {four, []share.Hired{of("one", share.OnTheWay, false, short)}, []share.Need{builder}, map[string][3]int{"builder": {1, 1, 1}}, ""},
		"one is on its way for two":        {four, []share.Hired{of("one", share.OnTheWay, false, short)}, []share.Need{builder, builder}, map[string][3]int{"builder": {2, 1, 2}}, "start builder"},
		"one is on its way for too long":   {four, []share.Hired{of("one", share.OnTheWay, false, long)}, nil, map[string][3]int{"builder": {0, 1, 0}}, "stop one"},
		"one is free for it":               {four, []share.Hired{of("one", share.JoinedNow, false, long)}, []share.Need{fits}, map[string][3]int{"builder": {1, 1, 1}}, ""},
		"one is lost":                      {four, []share.Hired{of("one", share.LostNow, false, long)}, []share.Need{builder}, map[string][3]int{"builder": {1, 1, 2}}, "start builder"},
		"one had no work for a moment":     {four, []share.Hired{of("one", share.JoinedNow, false, short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one had no work for long":         {four, []share.Hired{of("one", share.JoinedNow, false, short), of("two", share.JoinedNow, false, long)}, nil, map[string][3]int{"builder": {0, 2, 1}}, "stop two"},
		"one works":                        {four, []share.Hired{of("one", share.JoinedNow, false, time.Time{})}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one has to stay":                  {four, []share.Hired{of("one", share.JoinedNow, true, long)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn works":            {map[string][2]int{"builder": {1, 4}}, []share.Hired{turns(time.Time{})}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn is needed":        {map[string][2]int{"builder": {1, 4}}, []share.Hired{turns(short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, "replace one"},
		"one at its turn is not heard yet": {map[string][2]int{"builder": {1, 4}}, []share.Hired{unheard}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"work waits for one at its turn":   {four, []share.Hired{turns(short)}, []share.Need{builder}, map[string][3]int{"builder": {1, 1, 1}}, "replace one"},
		"one at its turn rests":            {four, []share.Hired{turns(short)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
		"one at its turn rested for long":  {four, []share.Hired{turns(long)}, nil, map[string][3]int{"builder": {0, 1, 0}}, "stop one"},
		"one at its turn is stopped first": {map[string][2]int{"builder": {1, 4}}, []share.Hired{of("two", share.JoinedNow, false, long.Add(-time.Hour)), turns(long)}, nil, map[string][3]int{"builder": {0, 2, 1}}, "stop one"},
		"no more than the fewest are idle": {map[string][2]int{"builder": {1, 4}}, []share.Hired{of("one", share.JoinedNow, false, long)}, nil, map[string][3]int{"builder": {0, 1, 1}}, ""},
	} {
		rows, due := share.Reckon(roles(c.numbers), c.all, c.needs, time.Minute, now)
		got := map[string][3]int{}
		for _, r := range rows {
			got[r.Role] = [3]int{r.Waiting, r.There, r.Wanted}
		}
		said := ""
		if due != nil {
			said = due.Act + " " + due.Object()
		}
		if !maps.Equal(got, c.want) || said != c.due {
			t.Errorf("%s: waiting, there and wanted are %v and %q is due, and not %v and %q", what, got, said, c.want, c.due)
		}
	}
}
