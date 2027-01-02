package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func poems(t *testing.T, change func(*Set)) *Set {
	t.Helper()
	steps := map[string]Step{
		"idea":  {Command: "vet", Pass: "write"},
		"write": {Agent: "poet", Skill: "verse", Pass: "sung", Raises: &Raises{Workflows: []string{"poem"}, Most: 9}},
		"judge": {Gates: [][]string{{"eye"}}, Pass: "sung"},
		"book":  {Stories: &Awaited{Done: []string{"sung"}, Cancelled: "lost"}, Pass: "sung"},
		"line":  {Queue: "press", Pass: "sung"},
		"stage": {},
		"shut":  {Park: true},
		"away":  {Park: true, For: ForPerson},
		"desk":  {Park: true, For: ForOrchestrator},
		"rest":  {Park: true, For: ForHold},
		"cell":  {Park: true},
		"sung":  {End: true},
		"lost":  {End: true},
	}
	parked := []string{"shut", "away", "desk", "rest"}
	routes := []Route{{From: parked, To: Prior}, {From: []string{"sung"}, To: "write"}}
	for _, to := range []string{"write", "judge", "book", "line", "stage", "shut", "away", "desk", "rest", "cell", "sung", "lost"} {
		routes = append(routes, Route{From: append([]string{Any}, parked...), To: to})
	}
	set := &Set{Workflows: map[string]Workflow{
		"poem":  {Name: "poem", Start: "idea", Steps: steps, Routes: routes},
		"print": {Name: "print", Start: "set", Steps: map[string]Step{"set": {Command: "vet", Pass: "out"}, "out": {End: true, Carried: "pass"}}},
	},
		Gates: map[string]Gate{"eye": {Person: "editor"}}, Queues: map[string]Queue{"press": {Workflow: "print", Start: "auto", Min: 1, Max: 5, AtOnce: 1}},
		Rules: Rules{Default: "poem"}, Depends: Depends{Tag: "after", MetBy: []string{"sung"}}}
	if change != nil {
		change(set)
	}
	return manned(set)
}

func after(step string, d time.Duration) func(*Set) {
	return func(s *Set) {
		if step == "" {
			s.Items = &Items{IssueAfter: Duration(d)}
			return
		}
		at := s.Workflows["poem"].Steps[step]
		at.IssueAfter = Duration(d)
		s.Workflows["poem"].Steps[step] = at
	}
}

func (w *world) poem(id, step string, tags ...string) {
	w.t.Helper()
	w.create(id, Created{Title: id, Tags: tags, Revision: Revision{ID: "r1"}})
	if step != "" {
		w.goes(id, step)
	}
}

func (w *world) goes(id, step string) {
	w.t.Helper()
	w.must(w.book.Move(id, step, "", "on", owner))
}

func (w *world) holdOn(id, other string, until time.Time) {
	w.t.Helper()
	w.must(w.book.Pause(id, other, until, "not now", keeper))
}

func (w *world) prints() {
	w.t.Helper()
	w.must(w.book.Start(w.queued(KindTask), satelle))
}

func (w *world) progress() Progress {
	w.t.Helper()
	applied, state := w.fold()
	return ProgressOf(applied, state, w.now())
}

func (w *world) stops(want string) {
	w.t.Helper()
	p, named := w.progress(), map[string]bool{}
	var said []string
	for _, s := range p.Stops {
		var ids []string
		for _, it := range s.Items {
			ids, named[it.ID] = append(ids, it.ID), true
		}
		said = append(said, s.Kind+" "+s.ID+": "+strings.Join(ids, " "))
	}
	if got := strings.Join(said, "; "); got != want || p.Nothing != len(named) {
		w.t.Fatalf("what stands still is %q with %d items, and not %q", got, p.Nothing, want)
	}
}

func (w *world) late(want ...string) {
	w.t.Helper()
	var got []string
	for _, s := range w.progress().Items {
		if s.Late {
			got = append(got, s.ID)
		}
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("%v are late, and not %v", got, want)
	}
}

func onQueue(change func(*Queue)) func(*Set) {
	return func(s *Set) {
		q := s.Queues["press"]
		change(&q)
		s.Queues["press"] = q
	}
}

func TestEachOpenItemHasTheOneThingThatMovesItNext(t *testing.T) {
	t.Parallel()
	noon := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	at := func(step string) func(*world) { return func(w *world) { w.poem("sto_1", step) } }
	for name, c := range map[string]struct {
		change     func(*Set)
		does       func(*world)
		want, says string
	}{
		"work that is due":    {nil, at("write"), "place write", "step write waits for a place"},
		"work under way":      {nil, func(w *world) { at("write")(w); w.does(KindAgent, "sto_1") }, "runs write", "step write is under way"},
		"a gate for a person": {nil, at("judge"), "person editor", "gate eye waits for editor"},
		"a hold with a time":  {nil, func(w *world) { at("")(w); w.holdOn("sto_1", "", noon) }, "time", "it goes on at 2026-12-22T12:00:00Z"},
		"a hold with an item": {nil, func(w *world) { at("")(w); w.poem("sto_2", ""); w.holdOn("sto_1", "sto_2", time.Time{}) }, "item  sto_2", "it waits for sto_2, which is at idea"},
		"a hold without an end": {nil, func(w *world) { at("")(w); w.pause("sto_1") }, "",
			"nothing moves it: its hold has neither a time nor an item"},
		"the tag of depends": {nil, func(w *world) {
			w.poem("sto_2", "")
			w.poem("sto_3", "")
			w.poem("sto_1", "", "after:sto_2", "after:sto_3")
		}, "item  sto_2 sto_3", "it waits for sto_2, which is at idea, and for sto_3, which is at idea"},
		"its stories": {nil, func(w *world) {
			at("book")(w)
			w.create("sto_2", Created{Title: "one of them", From: "sto_1"})
		}, "item  sto_2", "it waits for sto_2, which is at idea"},
		"a parked step":         {nil, at("shut"), "agent orchestrator", "it waits for the orchestrator"},
		"one for a person":      {nil, at("away"), "person operator", "it waits for the operator"},
		"one for the lead":      {nil, at("desk"), "agent orchestrator", "it waits for the orchestrator"},
		"one for nobody":        {nil, at("rest"), "", "nothing moves it: at rest it waits for nobody"},
		"one with no way out":   {nil, at("cell"), "", "nothing moves it: no route leads on from cell"},
		"a step with no pass":   {nil, at("stage"), "agent orchestrator", "it waits for the orchestrator"},
		"a queue that is ready": {nil, at("line"), "runs press", "queue press starts its task"},
		"a queue that waits":    {onQueue(func(q *Queue) { q.Wait = Duration(3 * time.Hour) }), at("line"), "time", "it goes on at 2026-12-22T12:00:00Z"},
		"a queue with too few":  {onQueue(func(q *Queue) { q.Min = 2 }), at("line"), "agent orchestrator", "queue press waits for the orchestrator"},
		"too few for one that only the owner starts early": {onQueue(func(q *Queue) { q.Min, q.By = 2, []string{"owner"} }), at("line"), "person owner", "queue press waits for owner"},
		"a queue that a person starts":                     {onQueue(func(q *Queue) { q.Start = ForPerson }), at("line"), "person operator", "queue press waits for the operator"},
		"too few for one that a person starts":             {onQueue(func(q *Queue) { q.Start, q.Min = ForPerson, 2 }), at("line"), "", "nothing moves it: queue press starts with 2"},
		"a queue whose task is under way": {nil, func(w *world) {
			w.poem("sto_2", "line")
			w.prints()
			at("line")(w)
		}, "place press", "queue press waits until a task of it ends"},
		"a story that is carried": {nil, func(w *world) { at("line")(w); w.prints() }, "item  tsk_00000001", "it waits for tsk_00000001, which is at set"},
		"an open action":          {nil, func(w *world) { at("stage")(w); w.asks("sto_1", toDo()) }, "person operator", "waits for the operator"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, poems(t, c.change))
			c.does(w)
			w.isMovedBy("sto_1", c.want, c.says)
		})
	}

	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight, "delivery.toml", inbox, strings.Replace(inbox, "\n\n", "\npass = \"backlog\"\n\n", 1)))
	w.exits("integration", 1)
	for _, id := range []string{"sto_2", "sto_1"} {
		w.create(id, Created{Tags: []string{"after:sto_9"}})
		w.settle()
	}
	w.isMovedBy("sto_1", "place backlog", "it waits for a place at step backlog")
}

func (w *world) isMovedBy(id, want, says string) {
	w.t.Helper()
	s := w.progress().Of(id)
	if got := strings.TrimRight(fmt.Sprintf("%s %s %s", s.By, s.Name, strings.Join(s.Items, " ")), " "); got != want || !strings.HasSuffix(s.Says, says) || s.Nothing != (want == "") {
		w.t.Errorf("%s is moved by %q, %+v, and not by %q, %q", id, got, *s, want, says)
	}
}

func TestAnItemThatWaitsForOneThatStandsStillIsFoundWithAllThatWaitForIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, nil))
	w.poem("sto_x", "")
	w.poem("sto_1", "", "after:sto_x")
	w.poem("sto_2", "")
	w.holdOn("sto_2", "sto_x", time.Time{})
	w.stops("")

	both := "item sto_x: sto_1 sto_2"
	w.goes("sto_x", "shut")
	w.stops(both)
	w.standsSaying("sto_1", "it waits for sto_x, which is at shut, where it is parked")
	w.goes("sto_x", Prior)
	w.stops("")
	w.holdOn("sto_x", "", w.now().Add(time.Hour))
	w.stops(both)
	w.standsSaying("sto_2", "it waits for sto_x, which is on hold at idea")
	w.unpause("sto_x")
	w.goes("sto_x", "lost")
	w.stops("item sto_x: sto_1")
	w.standsSaying("sto_1", "it waits for sto_x, which ended at lost without what was awaited")

	w.poem("sto_3", "", "after:sto_none")
	w.poem("sto_4", "", "after:sto_none")
	w.stops("item sto_x: sto_1; item sto_none: sto_3 sto_4")
	w.standsSaying("sto_3", "it waits for sto_none, which is not in the ledger")
}

func (w *world) standsSaying(id, says string) {
	w.t.Helper()
	if s := w.progress().Of(id); s.By != ByItem || s.Says != says || !s.Nothing {
		w.t.Errorf("%s has %+v, and not %q", id, *s, says)
	}
}

func TestItemsThatWaitForEachOtherAreFoundAsOneCircle(t *testing.T) {
	t.Parallel()
	for name, does := range map[string]func(*world){
		"by holds": func(w *world) {
			w.poem("sto_1", "")
			w.poem("sto_2", "")
			w.holdOn("sto_1", "sto_2", time.Time{})
			w.holdOn("sto_2", "sto_1", time.Time{})
		},
		"by tags": func(w *world) { w.poem("sto_1", "", "after:sto_2"); w.poem("sto_2", "", "after:sto_1") },
		"by both": func(w *world) {
			w.poem("sto_1", "", "after:sto_2")
			w.poem("sto_2", "")
			w.holdOn("sto_2", "sto_1", time.Time{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, poems(t, nil))
			does(w)
			w.stops("circle sto_1: sto_1 sto_2")
			w.poem("sto_3", "", "after:sto_2")
			w.stops("circle sto_1: sto_1 sto_2 sto_3")
			if circle := w.progress().Stops[0].Circle; !slices.Equal(circle, []string{"sto_1", "sto_2"}) {
				t.Errorf("the circle is %v", circle)
			}
		})
	}
}

func TestTheTimeOfTheStepGoesBeforeTheOneForAllItems(t *testing.T) {
	t.Parallel()
	const long, short = 48 * time.Hour, 2 * time.Hour
	both := func(step string) func(*Set) {
		return func(s *Set) { after("", long)(s); after(step, short)(s) }
	}
	ofQueue := func(s *Set) { after("", long)(s); onQueue(func(q *Queue) { q.IssueAfter = Duration(short) })(s) }
	hold := func(w *world) { w.holdOn("sto_1", "", w.now().Add(2*365*24*time.Hour)) }
	for name, c := range map[string]struct {
		change func(*Set)
		step   string
		also   func(*world)
		tags   []string
		late   time.Duration
	}{
		"for all, in the backlog":     {after("", long), "", nil, nil, long},
		"for all, at a parked step":   {after("", long), "shut", nil, nil, long},
		"for all, on hold":            {after("", long), "", hold, nil, long},
		"for all, for another item":   {after("", long), "", nil, []string{"after:sto_9"}, long},
		"for all, for a person":       {after("", long), "judge", nil, nil, long},
		"for all, for its stories":    {after("", long), "book", func(w *world) { w.create("sto_2", Created{From: "sto_1"}) }, nil, long},
		"for all, in a queue":         {after("", long), "line", nil, nil, long},
		"of the step in the backlog":  {both("idea"), "", nil, nil, short},
		"of the parked step":          {both("shut"), "shut", nil, nil, short},
		"of the parked step, on hold": {both("shut"), "shut", hold, nil, short},
		"of the step for a person":    {both("judge"), "judge", nil, nil, short},
		"of the queue":                {ofQueue, "line", nil, nil, short},
		"of the queue, on hold":       {ofQueue, "line", hold, nil, short},
		"of the step before a queue":  {func(s *Set) { ofQueue(s); after("line", 3*short)(s) }, "line", nil, nil, 3 * short},
		"of a step of zero":           {func(s *Set) { after("", long)(s); after("shut", 0)(s) }, "shut", nil, nil, long},
		"with none":                   {nil, "", hold, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, poems(t, c.change))
			w.poem("sto_1", c.step, c.tags...)
			came := w.now()
			if c.also != nil {
				c.also(w)
			}
			if c.late == 0 {
				w.pass(365 * 24 * time.Hour)
				w.late()
				return
			}
			w.pass(c.late - time.Second)
			w.late()
			w.pass(time.Second)
			if s := w.progress().Of("sto_1"); !s.Late || !s.Since.Equal(came) {
				t.Errorf("when the time is over it is %+v", s)
			}
		})
	}
}

func TestAnItemHeldThreeTimesIsLateAtTheSameMomentAsOneHeldOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, nil))
	w.poem("sto_1", "")
	w.poem("sto_2", "")
	came := w.now()
	w.pass(time.Hour)
	w.pause("sto_1")
	w.pause("sto_2")
	for range 2 {
		w.pass(5 * time.Hour)
		w.unpause("sto_2")
		w.pass(time.Minute)
		w.pause("sto_2")
	}
	_, err := w.book.Apply(poems(t, after("", 24*time.Hour)), owner)
	w.must(err)
	w.pass(came.Add(24*time.Hour - time.Second).Sub(w.now()))
	w.late()
	w.pass(time.Second)
	w.late("sto_1", "sto_2")
	w.pass(24 * time.Hour)
	w.unpause("sto_2")
	w.holdOn("sto_2", "", w.now().Add(time.Hour))
	w.late("sto_1", "sto_2")
}

func TestAMoveThatBringsAnItemNoNearerStartsTheTimeAgainOnlyOnceItWasOver(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	w := newWorld(t, poems(t, after("", day)))
	since := func(when string, want time.Time) {
		t.Helper()
		if s := w.progress().Of("sto_1"); !s.Since.Equal(want) {
			t.Errorf("%s it came nearer at %s, and not at %s", when, s.Since, want)
		}
	}
	w.poem("sto_1", "stage")
	came := w.now()
	w.pass(day - time.Hour)
	w.goes("sto_1", "shut")
	w.pass(time.Hour)
	w.late("sto_1")
	since("after a move to a parked step", came)

	w.goes("sto_1", Prior)
	w.late()
	since("after a return", came)
	w.pass(day - time.Second)
	w.late()
	w.pass(time.Second)
	w.late("sto_1")
	since("when the time is over once more", came)

	w.goes("sto_1", "judge")
	w.late()
	came = w.now()
	since("at a new step", came)
	w.pass(time.Hour)
	w.goes("sto_1", "stage")
	since("back at an earlier step", came)

	w.pass(2 * day)
	w.goes("sto_1", "sung")
	w.pass(2 * day)
	w.goes("sto_1", "write")
	w.late()
	since("when it begins again after its end", w.now())
}

func TestAStandstillNamesTheMovesThatTheWorkflowAllowsAndElseWhoCanMoveIt(t *testing.T) {
	t.Parallel()
	at := func(step string) func(*world) { return func(w *world) { w.poem("sto_1", step) } }
	only := func(from, to string, by ...string) func(*Set) {
		return func(s *Set) {
			after("", time.Hour)(s)
			flow := s.Workflows["poem"]
			flow.Routes = []Route{{From: []string{Any}, To: from}, {From: []string{from}, To: to, By: by}}
			s.Workflows["poem"] = flow
		}
	}
	const none = "the orchestrator has no move; "
	for name, c := range map[string]struct {
		change func(*Set)
		does   func(*world)
		want   string
	}{
		"a hold":                 {nil, func(w *world) { at("")(w); w.pause("sto_1") }, "next: satelle unhold sto_1"},
		"a parked step":          {only("shut", Prior), at("shut"), "next: satelle move sto_1 idea"},
		"a step for a person":    {only("away", Prior), at("away"), none + "the operator can: satelle move sto_1 idea"},
		"a route for one role":   {only("shut", Prior, "owner"), at("shut"), none + "owner can: satelle move sto_1 idea"},
		"an end for nobody here": {only("shut", "lost", "ghost"), at("shut"), none + "a person with the right answer can: satelle move sto_1 lost REASON"},
		"no route":               {nil, at("cell"), none + "whoever applies a commit with a route from cell can move it"},
		"a queue":                {func(s *Set) { after("", time.Hour)(s); onQueue(func(q *Queue) { q.Min = 2 })(s) }, at("line"), "next: satelle start press"},
		"one not in the ledger":  {nil, func(w *world) { w.poem("sto_1", "", "after:sto_none") }, "next: satelle move sto_1 write, or satelle move sto_1 judge, or satelle move sto_1 book, or satelle move sto_1 line, or satelle move sto_1 stage"},
		"another item": {nil, func(w *world) {
			w.poem("sto_2", "")
			w.pause("sto_2")
			w.poem("sto_1", "", "after:sto_2")
		}, "next: satelle unhold sto_2"},
		"one behind another": {only("shut", Prior), func(w *world) {
			w.poem("sto_3", "shut")
			w.poem("sto_2", "", "after:sto_3")
			w.poem("sto_1", "", "after:sto_2")
		}, "next: satelle move sto_3 idea"},
		"a circle": {nil, func(w *world) {
			at("")(w)
			w.poem("sto_2", "")
			w.holdOn("sto_1", "sto_2", time.Time{})
			w.holdOn("sto_2", "sto_1", time.Time{})
		}, "next: satelle unhold sto_2"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			begins := func() (*world, Still) {
				w := newWorld(t, poems(t, c.change))
				c.does(w)
				w.pass(time.Hour)
				return w, *w.progress().Of("sto_1")
			}
			w, s := begins()
			if got := NextMoves([]Still{s}); got != c.want {
				t.Errorf("it says %q, and not %q", got, c.want)
			}
			for _, m := range s.Moves {
				if m.By != Orchestrator {
					continue
				}
				w, _ = begins()
				switch said := strings.Fields(m.Command); said[1] {
				case "unhold":
					w.must(w.book.Unpause(said[2], "", orchestrator))
				case "move":
					w.must(w.book.Move(said[2], said[3], "", "", orchestrator))
				}
			}
		})
	}
}
