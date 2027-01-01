package lead_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestALeadThatStartsNothingSaysSoAndEachMachineGetsTheLeadOnce(t *testing.T) {
	testutil.Beside(t)
	const after = 4 * time.Second
	fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Standing(3, "4s")
	a, b, c := fl.Hosts[0], fl.Hosts[1], fl.Hosts[2]
	hosts := a.Role.Known()
	title := func(id int64) string { return "nothing starts: " + cloud.NameOf(hosts, id) + " leads" }
	raised := time.Now()
	a.RaiseAt("sto_1")
	a.Until("the lead says that nothing starts", func() bool { return a.NothingStarts().ID != 0 })
	first := a.NothingStarts()
	if first.Kind != engine.KindBlocker || first.For != engine.ForOrchestrator || first.Title != title(1) || first.Since.Before(raised) || !slices.Equal(first.Items, []string{"sto_1"}) || !slices.Equal(first.Machines, []string{a.Name()}) {
		t.Errorf("the action is %+v", first)
	}
	for _, says := range []string{first.Since.UTC().Format("15:04:05"), "1 item", "the press is jammed", cloud.NameOf(hosts, 1), cloud.NameOf(hosts, 2), cloud.NameOf(hosts, 3)} {
		holdsText(t, first.Reason, says)
	}
	if late := a.When(engine.OpTroubleRaised, `"`+query.TroubleStandstill+`"`)[0].Sub(first.Since); late < after || late > after+15*time.Second {
		t.Errorf("the action came %s after the last start", late)
	}
	c.Until("the last machine leads and nobody is left", func() bool {
		return c.MayAct() && c.NothingStarts().Title == title(3)+", and no other machine is left to lead"
	})
	time.Sleep(2 * after)
	last := c.NothingStarts()
	if last.ID != first.ID || !last.Since.Equal(first.Since) || !slices.Equal(last.Machines, []string{a.Name(), b.Name(), c.Name()}) {
		t.Errorf("after the moves the action is %+v, and it was %+v", last, first)
	}
	way := []int64{1, 2, 3}
	moved := c.LedBySatelle()
	if len(moved) != 2 {
		t.Fatalf("the lead was moved by %+v", moved)
	}
	for i, l := range moved {
		if l.From != cloud.NameOf(hosts, way[i]) || l.To != cloud.NameOf(hosts, way[i+1]) || !strings.Contains(l.Reason, "nothing was started since "+first.Since.UTC().Format("2006-01-02 15:04:05")) {
			t.Errorf("move %d is %+v", i+1, l)
		}
	}
	c.GaveBack.Clear()
	c.Until("the story ends and the action is over", func() bool { return c.Ended("sto_1") && c.NothingStarts().ID == 0 })
	if !c.MayAct() || len(c.LedTo()) != 2 {
		t.Errorf("once work starts the lead moves on: %+v", c.LedTo())
	}
}

func holdsText(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("%q does not hold %q", text, want)
	}
}

func TestAStandstillIsSeenWhileTheLoopHangsAndTheLeaseIsRenewed(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = "standstill_after = \"4s\"\n"
	fl := s.Fleet(2, "", nil, nil)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.Crowd.Mu.Lock()
	defer a.Crowd.Mu.Unlock()
	a.RaiseAt("sto_1")
	a.Until("the action is there", func() bool { return a.NothingStarts().ID != 0 })
	b.Until("the other machine leads and does the work", func() bool { return b.MayAct() && b.Ended("sto_1") })
	b.Until("the action is over", func() bool {
		return b.NothingStarts().ID == 0 && len(b.When(engine.OpTroubleEnded, query.TroubleStandstill)) == 1
	})
	if moved := b.LedBySatelle(); len(moved) != 1 {
		t.Errorf("the lead was moved by %+v", moved)
	}
}

func TestAnotherLeadGoesOnWithTheTimeOfTheStandstill(t *testing.T) {
	testutil.Beside(t)
	const after = time.Hour
	fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Standing(2, "1h")
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.RaiseAt("sto_1")
	said := func(m *hosttest.Member) (since time.Time) {
		prime, _ := cloud.PrimeOf(m.Role.Known())
		if o, _ := factory.Offered(prime); o.Still != nil {
			since = o.Still.Since
		}
		return since
	}
	b.Until("the other machine hears since when nothing starts", func() bool { return !said(b).IsZero() })
	since := said(b)
	b.Reopens()
	fl.StartsNothing(b)
	b.ServeNow()
	b.Until("it follows again", func() bool { return b.Role.Current() })
	a.Stop()
	b.Until("it leads", b.MayAct)
	raised := func(at time.Time) (all []ledger.Event) {
		t.Helper()
		hosttest.Must(t, b.NoteStandstill(t.Context(), at, func(do func()) { go do() }))
		return slices.DeleteFunc(b.Events0(), func(e ledger.Event) bool {
			return e.Operation != engine.OpTroubleRaised || !strings.Contains(e.Evidence, `"`+query.TroubleStandstill+`"`)
		})
	}
	if early := raised(since.Add(after - time.Second)); len(early) != 0 {
		t.Errorf("before the time the log has %+v", early)
	}
	found := raised(since.Add(after))
	if len(found) != 1 {
		t.Fatalf("at the time the log has %+v", found)
	}
	var action engine.Trouble
	hosttest.Must(t, json.Unmarshal([]byte(found[0].Evidence), &action))
	if !action.Since.Equal(since) || !slices.Equal(action.Machines, []string{a.Name(), b.Name()}) {
		t.Errorf("nothing starts since %s, and the action is %+v", since, action)
	}
}

func TestWorkThatWaitsForAPlaceALimitOrAHoldIsNoStandstill(t *testing.T) {
	testutil.Beside(t)
	conductor := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	gated := hosttest.WithHeavy(`"whole"`, "heavy_gates = 1\n")
	config := func(more string) string {
		return "name = \"trial\"\n[machine]\n" + more + "[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n"
	}
	takes := func(items int) map[string]factory.Offer { return map[string]factory.Offer{"attic": {Items: items}} }
	onBoth := func(w *hosttest.Trial) {
		w.Begin("sto_1", "host 1")
		w.Begin("sto_2", "host 2")
	}
	onThis := func(w *hosttest.Trial) { w.Begin("sto_1", "host 1") }
	unreadable := func(w *hosttest.Trial) {
		hosttest.Must(w.T, os.Rename(filepath.Join(w.Root, ".git"), filepath.Join(w.Root, "gone")))
		hosttest.Must(w.T, os.RemoveAll(w.Exports))
		hosttest.Must(w.T, os.RemoveAll(w.Runtime("commits")))
		if _, err := w.Config(w.T.Context()); err == nil {
			w.T.Fatal("the applied commit can still be read")
		}
	}
	for name, c := range map[string]struct {
		files map[string]string
		items int
		there map[string]factory.Offer
		first func(w *hosttest.Trial)
		then  func(w *hosttest.Trial)
		free  string
	}{
		"each machine is full":                     {items: 1, there: takes(1), first: onBoth},
		"the other one takes nothing for its load": {items: 1, there: map[string]factory.Offer{"attic": {Items: 1, Full: "pressed"}}, first: onThis},
		"the other one is held back by swap":       {items: 1, there: map[string]factory.Offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{hosttest.HeldBy(cloud.MeasureSwap)}}}}, first: onBoth},
		"the other one is held back by its load":   {items: 1, there: map[string]factory.Offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{hosttest.HeldBy(cloud.MeasureLoad)}}}}, first: onBoth},
		"the limit of the factory":                 {files: map[string]string{factory.ConfigFile: config("[parallel]\nlimit = 2\n")}, items: 9, there: takes(9), first: func(w *hosttest.Trial) { onBoth(w); w.Pace() }},
		"the limit of a group":                     {files: map[string]string{"workflows/rules.toml": "[[groups]]\nname = \"few\"\nsteps = [\"first\"]\nat_once = 1\n" + hosttest.OnlyRule}, items: 9, there: takes(9), first: onBoth},
		"the number of heavy gates":                {files: gated, items: 9, there: takes(9), first: onBoth},
		"everything is on hold": {items: 9, there: takes(9), first: func(w *hosttest.Trial) {
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				hosttest.Must(w.T, w.Book.Pause(id, "", time.Time{}, "no paper", conductor))
			}
		}},
		"an agent at its limit": {files: hosttest.AgentWork(), items: 9, there: map[string]factory.Offer{"attic": {Items: 9, Has: []string{factory.AgentOf("coder")}}}, first: func(w *hosttest.Trial) {
			limit := engine.Limit{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}, Until: time.Now().Add(time.Hour)}
			w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
		}},
		"the same agent below its limit":                      {files: hosttest.AgentWork(), items: 9, there: map[string]factory.Offer{"attic": {Items: 9, Has: []string{factory.AgentOf("coder")}}}, free: "nut, attic"},
		"the other machine has a place":                       {items: 1, there: takes(1), first: onThis, free: "attic"},
		"the other machine is held back and works on nothing": {items: 1, there: map[string]factory.Offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{hosttest.HeldBy(cloud.MeasureSwap)}}}}, first: onThis, free: "attic"},
		"this machine has a place":                            {items: 2, there: takes(1), first: onBoth, free: "nut"},
		"its commit is not sent":                              {items: 1, there: takes(1), first: func(w *hosttest.Trial) { onThis(w); w.Pushed.Clear() }, free: "attic"},
		"the other machine is passed over": {items: 1, there: takes(1), first: func(w *hosttest.Trial) {
			onThis(w)
			w.GaveBack.Store(share.Refusal{Worker: "host 2"}, share.Back{Until: time.Now().Add(time.Hour), Why: "it gave work back"})
		}, free: "attic"},
		"the applied commit can no longer be read": {items: 1, there: takes(1), first: onThis, then: unreadable, free: "attic"},
		"the applied commit could never be read":   {items: 1, there: takes(1), first: func(w *hosttest.Trial) { onThis(w); unreadable(w) }, free: "attic"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			files := c.files
			if files == nil {
				files = map[string]string{factory.ConfigFile: config("")}
			}
			w.Put(files)
			w.Able.Items = c.items
			w.HoldsAll(factory.AgentOf("coder"))
			w.SentStories("sto_1", "sto_2", "sto_3")
			hosttest.Must(t, w.TakeSettings(t.Context()))
			w.JoinedBy(c.there)
			if c.first != nil {
				c.first(w)
			}
			now := time.Now().Add(time.Minute)
			looks := func(at time.Time) {
				t.Helper()
				hosttest.Must(t, w.NoteStandstill(t.Context(), at, func(do func()) { go do() }))
			}
			looks(now)
			if c.then != nil {
				c.then(w)
			}
			looks(now.Add(5*time.Minute - time.Second))
			if found := w.NothingStarts(); found.ID != 0 {
				t.Errorf("before the time the action is %+v", found)
			}
			looks(now.Add(5 * time.Minute))
			found := w.NothingStarts()
			if (found.ID != 0) != (c.free != "") {
				t.Fatalf("the action is %+v", found)
			}
			if c.free != "" {
				holdsText(t, found.Reason, "with a free place at "+c.free+";")
			}
		})
	}
}

func TestOnlyTimeInWhichAMachineLeadsAndTheServerAnswersCountsForPassingTheLeadOn(t *testing.T) {
	testutil.Beside(t)
	start := time.Date(2027, 1, 1, 8, 6, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	for name, c := range map[string]struct {
		does func(s *factory.Standstill, sees func(second int, term uint64, last time.Time))
		want time.Duration
		led  []string
	}{
		"it leads all the time": {does: func(_ *factory.Standstill, sees func(int, uint64, time.Time)) { sees(100, 1, time.Time{}) }, want: 100 * time.Second, led: []string{"nut"}},
		"the server does not answer in between": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			s.Calls(at(10), true)
			s.Calls(at(20), false)
			s.Calls(at(30), false)
			sees(40, 1, time.Time{})
			s.Calls(at(60), true)
			sees(62, 1, time.Time{})
			sees(100, 1, time.Time{})
		}, want: 58 * time.Second, led: []string{"nut"}},
		"its lease ends and it leads again": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.Rests()
			s.Rests()
			sees(80, 2, time.Time{})
			sees(100, 2, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut"}},
		"another machine leads in between": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.Rests()
			text, err := hosttest.OfferText(factory.Offer{Items: 1, Still: &factory.StillSaid{Term: 2, Since: at(0), Led: []string{"nut", "mac"}}})
			hosttest.Must(t, err)
			s.Hears([]cloud.Host{{ID: 2, Offer: text}})
			sees(80, 3, time.Time{})
			sees(100, 3, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut", "mac"}},
		"a step starts in between": {does: func(_ *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(60, 1, at(59))
			sees(100, 1, at(59))
		}, want: 40 * time.Second, led: []string{"nut"}},
		"it has passed the lead on": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(70, 1, time.Time{})
			s.Passed(at(70), 2)
			sees(100, 1, time.Time{})
		}, want: 30 * time.Second, led: []string{"nut"}},
	} {
		s, led := &factory.Standstill{}, []string(nil)
		sees := func(second int, term uint64, last time.Time) {
			_, led = s.Sees(at(second), term, "nut", true, last, nil)
		}
		sees(0, 1, time.Time{})
		c.does(s, sees)
		if got := s.Served(at(100)); got != c.want || !slices.Equal(led, c.led) {
			t.Errorf("%s: it has led for %s and not %s, and %v led", name, got, c.want, led)
		}
	}
}

func TestALeadThatWasCutOffFromTheServerPassesTheLeadOnLater(t *testing.T) {
	testutil.Beside(t)
	const after, away = 6 * time.Second, 15 * time.Second
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Standing(2, "6s")
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.Role.Mu.Lock()
	a.Role.Until = a.Role.Until.Add(time.Hour)
	a.Role.Mu.Unlock()
	a.RaiseAt("sto_1")
	s.CutsOffPrime(a)
	time.Sleep(away)
	if a.NothingStarts().ID == 0 || len(a.LedTo()) != 0 {
		t.Errorf("while the server is away the action is %+v, and the lead was moved by %+v", a.NothingStarts(), a.LedTo())
	}
	a.Cut.Store(false)
	b.Until("the other machine leads", b.MayAct)
	b.Until("the log has the move", func() bool { return len(b.LedTo()) != 0 })
	if waited := b.When(engine.OpLed, "")[0].Sub(a.NothingStarts().Since); waited < after+10*time.Second {
		t.Errorf("the lead was passed on %s after the last start, and the server was away for %s of it", waited, away)
	}
}

func TestTheLeadIsPassedOnlyToAMachineThatCanLeadAndTakeWork(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.MachinesFile: "max_stories = 2\n[machines.idle]\nalias = \"i\"\n"})
	hosttest.Must(t, w.TakeSettings(t.Context()))
	w.Sets("idle", "max_stories=0")
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	led := []string{"earlier (host 2)"}
	for name, change := range map[string]func(h *cloud.Host, o *factory.Offer){
		"":                              func(*cloud.Host, *factory.Offer) {},
		"this machine":                  func(h *cloud.Host, _ *factory.Offer) { h.This = true },
		"one that has led already":      func(h *cloud.Host, _ *factory.Offer) { h.Machine = "earlier" },
		"one that only works":           func(h *cloud.Host, _ *factory.Offer) { h.Does = staff.Work },
		"one that handed the role back": func(h *cloud.Host, _ *factory.Offer) { h.HandedBack = true },
		"one that does not serve":       func(h *cloud.Host, _ *factory.Offer) { h.Serves = false },
		"one that is gone":              func(h *cloud.Host, _ *factory.Offer) { h.Gone = true },
		"one started without the role":  func(_ *cloud.Host, o *factory.Offer) { o.CanRun = []string{"worker"} },
		"one that makes its state":      func(_ *cloud.Host, o *factory.Offer) { o.Making = true },
		"one that cannot work":          func(_ *cloud.Host, o *factory.Offer) { o.Cannot = "the applied commit is away" },
		"one short of memory": func(_ *cloud.Host, o *factory.Offer) {
			o.Load = &cloud.Load{Short: &cloud.Shortage{Why: "free memory is 7%"}}
		},
		"one whose max_stories 0 counts": func(h *cloud.Host, _ *factory.Offer) { h.Machine = "idle" },
	} {
		h, o := cloud.Host{ID: 2, Machine: "mac", Serves: true}, factory.Offer{Items: 1}
		change(&h, &o)
		h.Offer, err = hosttest.OfferText(o)
		hosttest.Must(t, err)
		if got := w.MayTakeLead(w.InForce(c), h, led); got != (name == "") {
			t.Errorf("%q gets the lead: %t", name, got)
		}
	}
}

func TestAFactoryOfOneMachineSaysThatNothingStartsAndKeepsItsLead(t *testing.T) {
	testutil.Beside(t)
	const left = " leads, and no other machine is left to lead"
	says := func(m *hosttest.Member) {
		m.T.Helper()
		m.Until("the action says that no machine is left", func() bool { return strings.HasSuffix(m.NothingStarts().Title, left) })
		if !m.MayAct() || len(m.LedTo()) != 0 {
			m.T.Errorf("the lead was moved by %+v", m.LedTo())
		}
		m.GaveBack.Clear()
		m.Until("the story ends and the action is over", func() bool { return m.Ended("sto_1") && m.NothingStarts().ID == 0 })
	}
	t.Run("without a server", func(t *testing.T) {
		testutil.Beside(t)
		m := hosttest.Alone(t, nil)
		m.Parallel("[machine]\n", "[machine]\nstandstill_after = \"3s\"\n")
		m.GaveBack.Store(share.Refusal{Worker: factory.Worker}, share.Back{Until: time.Now().Add(time.Hour), Why: "the press is jammed"})
		m.ServeNow()
		m.RaiseAt("sto_1")
		says(m)
	})
	t.Run("with one", func(t *testing.T) {
		testutil.Beside(t)
		m := hosttest.NewSite(t, cloudtest.Migrated(t)).Standing(1, "3s").Hosts[0]
		m.RaiseAt("sto_1")
		says(m)
	})
}
