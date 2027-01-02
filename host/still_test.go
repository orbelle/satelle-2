package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (w *trial) nothingStarts() (found engine.Trouble) {
	for _, t := range w.openTroubles() {
		if t.Key == query.TroubleStandstill {
			return t
		}
	}
	return found
}

func (fl *fleet) startsNothing(members ...*member) {
	for _, m := range members {
		for i := range fl.hosts {
			m.gaveBack.Store(refusal{worker: cloud.Host{ID: int64(i + 1)}.Worker()}, back{time.Now().Add(time.Hour), "the press is jammed"})
		}
	}
}

func (s *site) standing(n int, after string) *fleet {
	s.t.Helper()
	s.grace = "standstill_after = \"" + after + "\"\n"
	fl := s.fleet(n, "", nil, nil)
	fl.ready()
	fl.startsNothing(fl.hosts...)
	return fl
}

func (m *member) when(operation, says string) (all []time.Time) {
	m.t.Helper()
	for _, e := range m.events0() {
		if e.Operation == operation && strings.Contains(e.Evidence, says) {
			at, err := time.Parse(time.RFC3339Nano, e.At)
			must(m.t, err)
			all = append(all, at)
		}
	}
	return all
}

func (m *member) ledBySatelle() (all []engine.Led) {
	m.t.Helper()
	for _, e := range m.ledTo() {
		var l engine.Led
		must(m.t, json.Unmarshal([]byte(e.Evidence), &l))
		if e.Actor != satelle.Name {
			m.t.Errorf("the lead was moved by %s", e.Actor)
		}
		all = append(all, l)
	}
	return all
}

func TestALeadThatStartsNothingSaysSoAndEachMachineGetsTheLeadOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const after = 4 * time.Second
		fl := memorySite(t).standing(3, "4s")
		a, b, c := fl.hosts[0], fl.hosts[1], fl.hosts[2]
		hosts := a.role.known()
		title := func(id int64) string { return "nothing starts: " + cloud.NameOf(hosts, id) + " leads" }
		raised := time.Now()
		a.raise("sto_1")
		a.until("the lead says that nothing starts", func() bool { return a.nothingStarts().ID != 0 })
		first := a.nothingStarts()
		if first.Kind != engine.KindBlocker || first.For != engine.ForOrchestrator || first.Title != title(1) || first.Since.Before(raised) || !slices.Equal(first.Items, []string{"sto_1"}) || !slices.Equal(first.Machines, []string{a.name()}) {
			t.Errorf("the action is %+v", first)
		}
		for _, says := range []string{first.Since.UTC().Format("15:04:05"), "1 item", "the press is jammed", cloud.NameOf(hosts, 1), cloud.NameOf(hosts, 2), cloud.NameOf(hosts, 3)} {
			holdsText(t, first.Reason, says)
		}
		if late := a.when(engine.OpTroubleRaised, `"`+query.TroubleStandstill+`"`)[0].Sub(first.Since); late < after || late > after+15*time.Second {
			t.Errorf("the action came %s after the last start", late)
		}
		c.until("the last machine leads and nobody is left", func() bool {
			return c.mayAct() && c.nothingStarts().Title == title(3)+", and no other machine is left to lead"
		})
		time.Sleep(2 * after)
		last := c.nothingStarts()
		if last.ID != first.ID || !last.Since.Equal(first.Since) || !slices.Equal(last.Machines, []string{a.name(), b.name(), c.name()}) {
			t.Errorf("after the moves the action is %+v, and it was %+v", last, first)
		}
		way := []int64{1, 2, 3}
		moved := c.ledBySatelle()
		if len(moved) != 2 {
			t.Fatalf("the lead was moved by %+v", moved)
		}
		for i, l := range moved {
			if l.From != cloud.NameOf(hosts, way[i]) || l.To != cloud.NameOf(hosts, way[i+1]) || !strings.Contains(l.Reason, "nothing was started since "+first.Since.UTC().Format("2006-01-02 15:04:05")) {
				t.Errorf("move %d is %+v", i+1, l)
			}
		}
		c.gaveBack.Clear()
		c.until("the story ends and the action is over", func() bool { return c.ended("sto_1") && c.nothingStarts().ID == 0 })
		if !c.mayAct() || len(c.ledTo()) != 2 {
			t.Errorf("once work starts the lead moves on: %+v", c.ledTo())
		}
	})
}

func holdsText(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("%q does not hold %q", text, want)
	}
}

func TestAStandstillIsSeenWhileTheLoopHangsAndTheLeaseIsRenewed(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.grace = "standstill_after = \"4s\"\n"
		fl := s.fleet(2, "", nil, nil)
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		a.crowd.mu.Lock()
		defer a.crowd.mu.Unlock()
		a.raise("sto_1")
		a.until("the action is there", func() bool { return a.nothingStarts().ID != 0 })
		b.until("the other machine leads and does the work", func() bool { return b.mayAct() && b.ended("sto_1") })
		b.until("the action is over", func() bool {
			return b.nothingStarts().ID == 0 && len(b.when(engine.OpTroubleEnded, query.TroubleStandstill)) == 1
		})
		if moved := b.ledBySatelle(); len(moved) != 1 {
			t.Errorf("the lead was moved by %+v", moved)
		}
	})
}

func TestAnotherLeadGoesOnWithTheTimeOfTheStandstill(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const after = time.Hour
		fl := memorySite(t).standing(2, "1h")
		a, b := fl.hosts[0], fl.hosts[1]
		a.raise("sto_1")
		said := func(m *member) (since time.Time) {
			prime, _ := cloud.PrimeOf(m.role.known())
			if o, _ := offered(prime); o.Still != nil {
				since = o.Still.Since
			}
			return since
		}
		b.until("the other machine hears since when nothing starts", func() bool { return !said(b).IsZero() })
		since := said(b)
		b.reopens()
		fl.startsNothing(b)
		b.serve()
		b.until("it follows again", func() bool { return b.role.current() })
		a.stop()
		b.until("it leads", b.mayAct)
		raised := func(at time.Time) (all []ledger.Event) {
			t.Helper()
			must(t, b.noteStandstill(t.Context(), at, func(do func()) { go do() }))
			return slices.DeleteFunc(b.events0(), func(e ledger.Event) bool {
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
		must(t, json.Unmarshal([]byte(found[0].Evidence), &action))
		if !action.Since.Equal(since) || !slices.Equal(action.Machines, []string{a.name(), b.name()}) {
			t.Errorf("nothing starts since %s, and the action is %+v", since, action)
		}
	})
}

func TestWorkThatWaitsForAPlaceALimitOrAHoldIsNoStandstill(t *testing.T) {
	t.Parallel()
	conductor := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	gated := withHeavy(`"whole"`, "heavy_gates = 1\n")
	config := func(more string) string {
		return "name = \"trial\"\n[machine]\n" + more + "[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n"
	}
	takes := func(items int) map[string]offer { return map[string]offer{"attic": {Items: items}} }
	onBoth := func(w *trial) {
		w.begin("sto_1", "host 1")
		w.begin("sto_2", "host 2")
	}
	onThis := func(w *trial) { w.begin("sto_1", "host 1") }
	unreadable := func(w *trial) {
		must(w.t, os.Rename(filepath.Join(w.Root, ".git"), filepath.Join(w.Root, "gone")))
		must(w.t, os.RemoveAll(w.exports))
		must(w.t, os.RemoveAll(w.runtime("commits")))
		if _, err := w.Config(w.t.Context()); err == nil {
			w.t.Fatal("the applied commit can still be read")
		}
	}
	for name, c := range map[string]struct {
		files map[string]string
		items int
		there map[string]offer
		first func(w *trial)
		then  func(w *trial)
		free  string
	}{
		"each machine is full":                     {items: 1, there: takes(1), first: onBoth},
		"the other one takes nothing for its load": {items: 1, there: map[string]offer{"attic": {Items: 1, Full: "pressed"}}, first: onThis},
		"the other one is held back by swap":       {items: 1, there: map[string]offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{heldBy(cloud.MeasureSwap)}}}}, first: onBoth},
		"the other one is held back by its load":   {items: 1, there: map[string]offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{heldBy(cloud.MeasureLoad)}}}}, first: onBoth},
		"the limit of the factory":                 {files: map[string]string{configFile: config("[parallel]\nlimit = 2\n")}, items: 9, there: takes(9), first: func(w *trial) { onBoth(w); w.pace() }},
		"the limit of a group":                     {files: map[string]string{"workflows/rules.toml": "[[groups]]\nname = \"few\"\nsteps = [\"first\"]\nat_once = 1\n" + onlyRule}, items: 9, there: takes(9), first: onBoth},
		"the number of heavy gates":                {files: gated, items: 9, there: takes(9), first: onBoth},
		"everything is on hold": {items: 9, there: takes(9), first: func(w *trial) {
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				must(w.t, w.Book.Pause(id, "", time.Time{}, "no paper", conductor))
			}
		}},
		"an agent at its limit": {files: agentWork(), items: 9, there: map[string]offer{"attic": {Items: 9, Has: []string{agentOf("coder")}}}, first: func(w *trial) {
			limit := engine.Limit{Account: engine.Account{Agent: "coder", Program: "claude", Model: "coder"}, Until: time.Now().Add(time.Hour)}
			w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
		}},
		"the same agent below its limit":                      {files: agentWork(), items: 9, there: map[string]offer{"attic": {Items: 9, Has: []string{agentOf("coder")}}}, free: "nut, attic"},
		"the other machine has a place":                       {items: 1, there: takes(1), first: onThis, free: "attic"},
		"the other machine is held back and works on nothing": {items: 1, there: map[string]offer{"attic": {Items: 9, Load: &cloud.Load{Held: []cloud.Shortage{heldBy(cloud.MeasureSwap)}}}}, first: onThis, free: "attic"},
		"this machine has a place":                            {items: 2, there: takes(1), first: onBoth, free: "nut"},
		"its commit is not sent":                              {items: 1, there: takes(1), first: func(w *trial) { onThis(w); w.pushed.Clear() }, free: "attic"},
		"the other machine is passed over": {items: 1, there: takes(1), first: func(w *trial) {
			onThis(w)
			w.gaveBack.Store(refusal{worker: "host 2"}, back{time.Now().Add(time.Hour), "it gave work back"})
		}, free: "attic"},
		"the applied commit can no longer be read": {items: 1, there: takes(1), first: onThis, then: unreadable, free: "attic"},
		"the applied commit could never be read":   {items: 1, there: takes(1), first: func(w *trial) { onThis(w); unreadable(w) }, free: "attic"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			files := c.files
			if files == nil {
				files = map[string]string{configFile: config("")}
			}
			w.put(files)
			w.able.items = c.items
			w.holdsAll(agentOf("coder"))
			w.sentStories("sto_1", "sto_2", "sto_3")
			must(t, w.takeSettings(t.Context()))
			w.joinedBy(c.there)
			if c.first != nil {
				c.first(w)
			}
			now := time.Now().Add(time.Minute)
			looks := func(at time.Time) {
				t.Helper()
				must(t, w.noteStandstill(t.Context(), at, func(do func()) { go do() }))
			}
			looks(now)
			if c.then != nil {
				c.then(w)
			}
			looks(now.Add(5*time.Minute - time.Second))
			if found := w.nothingStarts(); found.ID != 0 {
				t.Errorf("before the time the action is %+v", found)
			}
			looks(now.Add(5 * time.Minute))
			found := w.nothingStarts()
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
	t.Parallel()
	start := time.Date(2027, 1, 1, 8, 6, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	for name, c := range map[string]struct {
		does func(s *standstill, sees func(second int, term uint64, last time.Time))
		want time.Duration
		led  []string
	}{
		"it leads all the time": {does: func(_ *standstill, sees func(int, uint64, time.Time)) { sees(100, 1, time.Time{}) }, want: 100 * time.Second, led: []string{"nut"}},
		"the server does not answer in between": {does: func(s *standstill, sees func(int, uint64, time.Time)) {
			s.calls(at(10), true)
			s.calls(at(20), false)
			s.calls(at(30), false)
			sees(40, 1, time.Time{})
			s.calls(at(60), true)
			sees(62, 1, time.Time{})
			sees(100, 1, time.Time{})
		}, want: 58 * time.Second, led: []string{"nut"}},
		"its lease ends and it leads again": {does: func(s *standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.rests()
			s.rests()
			sees(80, 2, time.Time{})
			sees(100, 2, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut"}},
		"another machine leads in between": {does: func(s *standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.rests()
			text, err := offerText(offer{Items: 1, Still: &stillSaid{Term: 2, Since: at(0), Led: []string{"nut", "mac"}}})
			must(t, err)
			s.hears([]cloud.Host{{ID: 2, Offer: text}})
			sees(80, 3, time.Time{})
			sees(100, 3, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut", "mac"}},
		"a step starts in between": {does: func(_ *standstill, sees func(int, uint64, time.Time)) {
			sees(60, 1, at(59))
			sees(100, 1, at(59))
		}, want: 40 * time.Second, led: []string{"nut"}},
		"it has passed the lead on": {does: func(s *standstill, sees func(int, uint64, time.Time)) {
			sees(70, 1, time.Time{})
			s.passed(at(70), 2)
			sees(100, 1, time.Time{})
		}, want: 30 * time.Second, led: []string{"nut"}},
	} {
		s, led := &standstill{}, []string(nil)
		sees := func(second int, term uint64, last time.Time) {
			_, led = s.sees(at(second), term, "nut", true, last, nil)
		}
		sees(0, 1, time.Time{})
		c.does(s, sees)
		if got := s.served(at(100)); got != c.want || !slices.Equal(led, c.led) {
			t.Errorf("%s: it has led for %s and not %s, and %v led", name, got, c.want, led)
		}
	}
}

func TestALeadThatWasCutOffFromTheServerPassesTheLeadOnLater(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const after, away = 6 * time.Second, 15 * time.Second
		s := memorySite(t)
		fl := s.standing(2, "6s")
		a, b := fl.hosts[0], fl.hosts[1]
		a.role.mu.Lock()
		a.role.until = a.role.until.Add(time.Hour)
		a.role.mu.Unlock()
		a.raise("sto_1")
		s.cutsOffPrime(a)
		time.Sleep(away)
		if a.nothingStarts().ID == 0 || len(a.ledTo()) != 0 {
			t.Errorf("while the server is away the action is %+v, and the lead was moved by %+v", a.nothingStarts(), a.ledTo())
		}
		a.cut.Store(false)
		b.until("the other machine leads", b.mayAct)
		b.until("the log has the move", func() bool { return len(b.ledTo()) != 0 })
		if waited := b.when(engine.OpLed, "")[0].Sub(a.nothingStarts().Since); waited < after+10*time.Second {
			t.Errorf("the lead was passed on %s after the last start, and the server was away for %s of it", waited, away)
		}
	})
}

func TestTheLeadIsPassedOnlyToAMachineThatCanLeadAndTakeWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.idle]\nalias = \"i\"\n"})
	must(t, w.takeSettings(t.Context()))
	w.sets("idle", "max_stories=0")
	c, err := w.Config(t.Context())
	must(t, err)
	led := []string{"earlier (host 2)"}
	for name, change := range map[string]func(h *cloud.Host, o *offer){
		"":                               func(*cloud.Host, *offer) {},
		"this machine":                   func(h *cloud.Host, _ *offer) { h.This = true },
		"one that has led already":       func(h *cloud.Host, _ *offer) { h.Machine = "earlier" },
		"one that only works":            func(h *cloud.Host, _ *offer) { h.Does = staff.Work },
		"one that handed the role back":  func(h *cloud.Host, _ *offer) { h.HandedBack = true },
		"one that does not serve":        func(h *cloud.Host, _ *offer) { h.Serves = false },
		"one that is gone":               func(h *cloud.Host, _ *offer) { h.Gone = true },
		"one started without the role":   func(_ *cloud.Host, o *offer) { o.CanRun = []string{"worker"} },
		"one that makes its state":       func(_ *cloud.Host, o *offer) { o.Making = true },
		"one that cannot work":           func(_ *cloud.Host, o *offer) { o.Cannot = "the applied commit is away" },
		"one short of memory":            func(_ *cloud.Host, o *offer) { o.Load = &cloud.Load{Short: &cloud.Shortage{Why: "free memory is 7%"}} },
		"one whose max_stories 0 counts": func(h *cloud.Host, _ *offer) { h.Machine = "idle" },
	} {
		h, o := cloud.Host{ID: 2, Machine: "mac", Serves: true}, offer{Items: 1}
		change(&h, &o)
		h.Offer, err = offerText(o)
		must(t, err)
		if got := w.mayTakeLead(w.inForce(c), h, led); got != (name == "") {
			t.Errorf("%q gets the lead: %t", name, got)
		}
	}
}

func TestAFactoryOfOneMachineSaysThatNothingStartsAndKeepsItsLead(t *testing.T) {
	t.Parallel()
	const left = " leads, and no other machine is left to lead"
	says := func(m *member) {
		m.t.Helper()
		m.until("the action says that no machine is left", func() bool { return strings.HasSuffix(m.nothingStarts().Title, left) })
		if !m.mayAct() || len(m.ledTo()) != 0 {
			m.t.Errorf("the lead was moved by %+v", m.ledTo())
		}
		m.gaveBack.Clear()
		m.until("the story ends and the action is over", func() bool { return m.ended("sto_1") && m.nothingStarts().ID == 0 })
	}
	t.Run("without a server", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			m := alone(t, nil)
			m.parallel("[machine]\n", "[machine]\nstandstill_after = \"3s\"\n")
			m.gaveBack.Store(refusal{worker: worker}, back{time.Now().Add(time.Hour), "the press is jammed"})
			m.serve()
			m.raise("sto_1")
			says(m)
		})
	})
	t.Run("with one", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			m := memorySite(t).standing(1, "3s").hosts[0]
			m.raise("sto_1")
			says(m)
		})
	})
}
