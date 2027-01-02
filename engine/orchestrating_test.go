package engine

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const steering = `name = "steering"
start = "steer"

[steps.steer]
agent = "steward"
prime = true
orchestrates = true
pass = "over"

[steps.over]
end = true

[schedules.steer]
workflow = "steering"
every = "24h"
on = "factory"
repository = "child"

[schedules.tend]
workflow = "steering"
every = "24h"
on = "factory"
repository = "child"
`

const seat = "s-1"

type steered struct{ *world }

func newSteered(t *testing.T, changes ...string) *steered {
	t.Helper()
	return steeredBy(t, steering, changes...)
}

func steeredBy(t *testing.T, flow string, changes ...string) *steered {
	t.Helper()
	set := manned(scheduling(t, flow, changes...))
	set.Actions = &Actions{First: ForOrchestrator}
	set.Trial = &Trials{Ends: []string{"pr"}}
	set.StandIn = &StandIn{GoneAfter: Duration(15 * time.Minute), YieldsAfter: Duration(time.Hour)}
	if _, err := Check(set); err != nil {
		t.Fatal(err)
	}
	return &steered{newWorld(t, set)}
}

func (w *steered) steward(there bool) Actor {
	w.t.Helper()
	ids, err := w.book.StartSchedule("steer", "", nil, w.newID, keeper)
	w.must(err)
	w.must(w.book.begin(w.first(KindAgent, ids[0]), satelle, "host 1", Author{Session: seat}))
	by := Actor{Name: "steward", Kind: ledger.KindAgent, Roles: []string{Orchestrator}, StandsIn: &StandsIn{Item: ids[0], Session: seat}}
	return seeing(by, there)
}

func seeing(by Actor, there bool) Actor {
	in := *by.StandsIn
	in.There = there
	by.StandsIn = &in
	return by
}

func (w *steered) stopped(id string) {
	w.t.Helper()
	w.create(id, Created{})
	w.must(w.book.Move(id, "blocked", "", "stuck", owner))
}

func (w *steered) asked(id string, c *Call) uint64 {
	w.t.Helper()
	action, err := w.book.Ask(id, *c, keeper)
	w.must(err)
	return action
}

func (w *steered) tells(id string) uint64 {
	w.t.Helper()
	message, err := w.book.Tell(id, "is it seen", owner)
	w.must(err)
	return message
}

func (w *steered) ends(by Actor) {
	w.t.Helper()
	open := w.item(by.StandsIn.Item).Open[""]
	w.must(w.book.Finish(open.Answer(Passed, ""), satelle))
}

func TestAnAgentDealsOnlyWithWhatHasWaitedWhileASessionIsThere(t *testing.T) {
	t.Parallel()
	const fresh = "a session is there: an agent begins on it once it has waited for longer than 1h0m0s"
	w := newSteered(t)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5", "sto_6"} {
		w.create(id, Created{})
	}
	w.stopped("sto_7")
	old, message, blocker := w.asked("sto_1", toDecide()), w.tells("sto_2"), w.raisesAs(orchestrator, blockerOn(""), 0)
	w.pass(time.Hour)
	by := w.steward(true)
	w.refused(w.book.Reply(old, "1", "it is dear", by), fresh)
	w.pass(time.Minute)
	young, late := w.asked("sto_3", toDecide()), w.raisesAs(orchestrator, limitOn(""), 0)
	w.must(w.book.Move("sto_4", "blocked", "", "stuck", owner))
	recent := w.tells("sto_5")
	w.refused(w.book.Create("sto_8", Created{}, by), "steward has begun on nothing that waited for the orchestrator")
	w.refused(w.book.Pause("sto_6", "", time.Time{}, "not now", by), "has begun on nothing")
	w.refused(w.book.Reply(young, "1", "it is dear", by), fresh)
	w.refused(w.book.Resolve(late, "a new disk", by), fresh)
	w.refused(w.book.AnswerWish(recent, "it is", by), fresh)
	w.refused(w.book.Move("sto_4", "backlog", "", "again", by), fresh)
	w.refused(w.book.BeginOn(strconv.FormatUint(young, 10), by), fresh)
	w.raisesAs(by, limitOn("sto_6"), 0)

	w.must(w.book.Reply(old, "1", "it is dear", by))
	w.must(w.book.Resolve(blocker, "a new quill", by))
	w.must(w.book.AnswerWish(message, "it is", by))
	w.must(w.book.Move("sto_7", "backlog", "", "again", by))
	w.must(w.book.Create("sto_8", Created{}, by))
	w.must(w.book.Pause("sto_6", "", time.Time{}, "not now", by))
	added := w.asked("sto_2", toDecide())
	w.refused(w.book.Reply(added, "1", "it is dear", by), fresh)
	w.refused(w.book.Move("sto_2", "blocked", "", "stuck", by), fresh)

	w.must(w.book.BeginOn("sto_4", seeing(by, false)))
	w.must(w.book.Move("sto_4", "backlog", "", "again", by))
	w.refused(w.book.Reply(young, "1", "it is dear", by), fresh)
	w.must(w.book.Reply(young, "1", "it is dear", seeing(by, false)))
}

func TestAnItemThatLacksItsFilesCanBeBegunOn(t *testing.T) {
	t.Parallel()
	w := newSteered(t)
	w.create("sto_1", Created{})
	lacks := Matter{What: "sto_1", Item: "sto_1", Title: "waits for its files", Since: w.now()}
	w.pass(time.Minute)
	all, err := w.book.Offers(orchestrator, Presence{There: true, Lacks: []Matter{lacks}})
	w.must(err)
	if len(all) != 1 || all[0].Matter != lacks || all[0].Refused != "" {
		t.Errorf("what waits is %+v", all)
	}
	w.refused(w.book.BeginOn("sto_1", orchestrator), "sto_1 does not wait for the orchestrator")
	w.must(w.book.BeginOn("sto_1", orchestrator, lacks))
	if c := w.book.f.state.Orchestrating; len(c) != 1 || c[0].What != "sto_1" {
		t.Errorf("begun is %+v", c)
	}
}

func TestAnOfferedQueueWaitsSinceItCouldBeStarted(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "factory.toml", `start = "auto"`, `start = "orchestrator"`, "factory.toml", "min = 1", "min = 2", "delivery.toml", `start = "backlog"`, `start = "approved"`,
		"delivery.toml", `needs = ["unit", "review"]`, "")
	since := func() (at time.Time) {
		t.Helper()
		all, err := w.book.Offers(owner, Presence{There: true})
		w.must(err)
		for _, o := range all {
			if o.What == "release" {
				at = o.Since
			}
		}
		return at
	}
	queues := func(id string) time.Time {
		w.pass(time.Hour)
		w.create(id, Created{})
		return w.now()
	}
	queues("sto_1")
	if at := since(); !at.IsZero() {
		t.Fatalf("with one item the queue waits since %s", at)
	}
	second := queues("sto_2")
	queues("sto_3")
	if at := since(); !at.Equal(second) {
		t.Fatalf("the queue waits since %s, and could be started since %s", at, second)
	}
	w.pass(2 * time.Hour)
	by := w.steward(true)
	offer := w.first(KindOffer, "")
	offer.Item = "tsk_9"
	w.must(w.book.Start(offer, by))
	if c := w.book.f.state.Orchestrating; len(c) != 1 || c[0].What != "release" {
		t.Errorf("the start of the queue began on %+v", c)
	}
}

func TestASessionAndAnAgentLeaveAloneWhatTheOtherHasBegunOn(t *testing.T) {
	t.Parallel()
	w := newSteered(t)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		w.stopped(id)
	}
	message := w.tells("sto_1")
	w.pass(2 * time.Hour)
	by := w.steward(false)
	w.must(w.book.BeginOn("sto_1", by))
	held := "steward, the agent of " + by.StandsIn.Item + ", acts as the orchestrator and has begun on sto_1"
	w.refused(w.book.Move("sto_1", "backlog", "", "again", orchestrator), held)
	w.refused(w.book.AnswerWish(message, "it is", orchestrator), held)
	w.refused(w.book.BeginOn("sto_1", orchestrator), held)
	w.must(w.book.Move("sto_1", "backlog", "", "again", owner))
	w.refused(w.book.Pause("sto_1", "", time.Time{}, "not now", orchestrator), held)
	w.refused(w.book.Leave("sto_1", orchestrator), "conductor has not begun on sto_1")
	w.must(w.book.Leave("sto_1", by))
	w.must(w.book.Pause("sto_1", "", time.Time{}, "not now", orchestrator))

	w.must(w.book.BeginOn("sto_2", orchestrator))
	there := seeing(by, true)
	const theirs = "a session, conductor, has begun on sto_2"
	w.refused(w.book.Move("sto_2", "backlog", "", "again", there), theirs)
	w.must(w.book.Move("sto_3", "backlog", "", "again", there))
	w.must(w.book.Leave("sto_2", orchestrator))
	w.must(w.book.BeginOn("sto_2", there))
	w.must(w.book.Leave("sto_2", there))
	w.must(w.book.BeginOn("sto_2", orchestrator))
	w.refused(w.book.BeginOn("sto_2", there), theirs)
	w.must(w.book.BeginOn("sto_2", by))
	w.must(w.book.Leave("sto_2", by))
	w.must(w.book.BeginOn("sto_4", orchestrator))
	w.pass(time.Hour)
	w.refused(w.book.BeginOn("sto_4", there), "has begun on sto_4")
	w.pass(time.Minute)
	w.must(w.book.BeginOn("sto_4", there))

	w.refused(w.book.Move("sto_4", "backlog", "", "again", orchestrator), "has begun on sto_4")
	w.ends(by)
	w.must(w.book.Move("sto_4", "backlog", "", "again", orchestrator))
	w.refused(w.book.Move("sto_3", "blocked", "", "stuck", by), "is over")
}

func TestAScheduledTaskEndsWithoutAnAgentWhenNothingHasWaitedForLong(t *testing.T) {
	t.Parallel()
	w := newSteered(t)
	there := true
	w.loop.Presence = func() Presence { return Presence{There: there} }
	w.loop.Author = func(a Action) (Author, error) { return Author{Session: "s-" + a.Item, Agent: a.Agent}, nil }
	w.stopped("sto_1")
	runs := func(called int, cause string) {
		t.Helper()
		ids, err := w.book.StartSchedule("steer", "", nil, w.newID, keeper)
		w.must(err)
		before := len(w.seen)
		w.settle()
		if it := w.item(ids[0]); !it.Ended || it.Run.Cause != cause || len(w.seen)-before != called {
			t.Errorf("the run ended as %+v, and the agent was called %d times", it.Run, len(w.seen)-before)
		}
	}
	w.pass(30 * time.Minute)
	runs(0, CauseNothing)
	there = false
	runs(1, CausePass)
	there = true
	w.pass(31 * time.Minute)
	w.must(w.book.BeginOn("sto_1", orchestrator))
	runs(0, CauseNothing)
	w.must(w.book.Leave("sto_1", orchestrator))
	runs(1, CausePass)
}

func TestTwoAgentsNeverActAsTheOrchestratorAtOnce(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "delivery.toml", "[steps.code]\nagent = \"coder\"", "[steps.code]\nagent = \"coder\"\nprime = true\norchestrates = true", "delivery.toml", `start = "backlog"`, `start = "code"`)
	var tasks []string
	for _, name := range []string{"steer", "tend"} {
		ids, err := w.book.StartSchedule(name, "", nil, w.newID, keeper)
		w.must(err)
		tasks = append(tasks, ids...)
	}
	w.create("sto_1", Created{Revision: Revision{ID: "r"}})
	first, second := w.first(KindAgent, tasks[0]), w.first(KindAgent, tasks[1])
	w.must(w.book.Do(first, satelle, "host 1"))
	w.refused(w.another("host-2").Book.Do(second, satelle, "host 2"), "is no longer due")
	waits := "waits until " + tasks[0] + " has ended, whose agent acts as the orchestrator"
	for _, id := range []string{tasks[1], "sto_1"} {
		if a := w.first(KindWait, id); a.Reason != waits {
			t.Errorf("%s %s", id, a.Reason)
		}
	}
	set := *w.book.f.applied.set(w.book.f.applied.Current)
	set.Source = "tried"
	w.write("try_1", "story.txt", "a trial")
	w.must(w.book.Try("try_1", Created{Revision: Revision{ID: "r"}}, &set, owner))
	w.must(w.book.Do(w.first(KindAgent, "try_1"), satelle, "host 1"))
	w.passed(first)
	w.must(w.book.Do(w.first(KindAgent, tasks[1]), satelle, "host 1"))
}

func TestAnAgentThatOrchestratesIsRefusedWhatASessionIsRefused(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "delivery.toml", `gates = ["story-shape"]`, `gates = ["editor"]`)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		w.create(id, Created{Revision: Revision{ID: "r"}})
	}
	by := w.steward(false)
	marked, allow, plain := w.asked("sto_1", toDecide()), w.asked("sto_2", toAllow()), w.asked("sto_3", toDecide())
	w.must(w.book.Release(marked, "the budget", keeper))
	own, err := w.book.Ask("sto_4", *toDecide(), by)
	w.must(err)
	for _, who := range []Actor{by, orchestrator} {
		w.refused(w.book.Reply(marked, "1", "it is dear", who), "is only for the operator")
		w.refused(w.book.Reply(allow, ReplyOnce, "go on", who), "is only for the operator")
	}
	w.refused(w.book.Reply(own, "1", "it is dear", by), "the orchestrator asked for action")
	w.create("sto_5", Created{Revision: Revision{ID: "r"}})
	gate := w.starting("sto_5", "editor")
	w.must(w.book.Do(gate, satelle, ""))
	w.refused(w.book.Finish(gate.Answer(Passed, "it is well"), by), "is for the person editor to answer")
	w.must(w.book.Reply(plain, "1", "it is dear", by))
	w.must(w.book.Pause("sto_3", "", time.Time{}, "not now", by))
	w.must(w.book.Move("sto_5", "blocked", "", "stuck", by))
	w.refused(w.book.BeginOn(by.StandsIn.Item, by), "nobody acts on their own work")
	w.refused(w.book.Reword(by.StandsIn.Item, Created{Title: "easier"}, by), "cannot be revised")
	if _, err := w.book.Tell(by.StandsIn.Item, "it goes well", by); err == nil {
		t.Error("it acts on its own task")
	}

	events, _ := w.store.Read(0)
	last := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Operation == OpPaused })
	if e := events[last]; e.Actor != "steward" || !strings.Contains(e.Evidence, `"Orchestrates":{"Task":"`+by.StandsIn.Item+`","Step":"steer","Agent":"steward"`) {
		t.Errorf("the hold is recorded by %s with %s", e.Actor, e.Evidence)
	}
	w.ends(by)
	w.refused(w.book.Unpause("sto_3", "now", by), "is over")
}

func TestAnAgentThatOrchestratesIsNotOfferedANoteOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newSteered(t)
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
	}
	note, message := w.leaves("sto_1", "Mind the margin", orchestrator), w.tells("sto_2")
	by := w.steward(false)
	own := w.leaves("sto_3", "Use the old quill", by)
	all, err := w.book.Offers(by, Presence{})
	w.must(err)
	var offered []string
	for _, o := range all {
		offered = append(offered, o.What)
	}
	if !slices.Equal(offered, []string{strconv.FormatUint(message, 10)}) {
		t.Errorf("it is offered %v, and not only message %d", offered, message)
	}
	for _, n := range []uint64{note, own} {
		w.refused(w.book.BeginOn(strconv.FormatUint(n, 10), by), "does not wait for the orchestrator")
	}
}

func TestAnAgentThatOrchestratesAnswersAGateThatLetsIt(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "delivery.toml", `gates = ["story-shape"]`, `gates = [["editor", "owner"]]`, "factory.toml", "[gates.editor]\n", "[gates.editor]\norchestrator = true\nquestion = \"Is it well?\"\nyes = \"It goes on.\"\nno = \"It goes back.\"\n",
		"factory.toml", "[gates.owner]\n", "[gates.owner]\norchestrator = true\nquestion = \"Is it wise?\"\nyes = \"It goes on.\"\nno = \"It goes back.\"\n")
	asks := func(id, gate string) *OpenCall {
		t.Helper()
		w.must(w.book.Do(w.starting(id, gate), satelle, ""))
		return w.item(id).Open[key(gate, 0)].Call
	}
	w.create("sto_1", Created{Tags: []string{"risk:high"}, Revision: Revision{ID: "r"}})
	first := asks("sto_1", "editor")
	w.pass(2 * time.Hour)
	second := asks("sto_1", "owner")
	by := w.steward(true)
	w.refused(w.book.Reply(second.ID, "yes", "it is wise", by), "a session is there")
	w.must(w.book.Reply(first.ID, "yes", "it is well", by))
	w.must(w.book.Finish(w.item("sto_1").Open["owner#0"].Answer(Failed, "it is not wise"), seeing(by, false)))
	it := w.item("sto_1")
	if a, b := it.Results["editor#0"], it.Results["owner#0"]; a.Verdict != Passed || b.Verdict != Failed || b.Reason != "it is not wise" {
		t.Errorf("the gates have %+v and %+v", a, b)
	}
	w.ends(by)
	w.create("sto_2", Created{Revision: Revision{ID: "r"}})
	w.refused(w.book.Reply(asks("sto_2", "editor").ID, "yes", "it is well", by), "is over")
}

const daily = "every = \"24h\"\n"

type woken struct {
	*steered
	sees Presence
	acts func(Actor) error
}

func newWoken(t *testing.T, flow string, changes ...string) *woken {
	t.Helper()
	w := &woken{steered: steeredBy(t, flow, changes...)}
	w.loop.Machines = func() (serving, kept []string, known bool) { return []string{"host 1"}, []string{"host 1"}, true }
	w.loop.Presence = func() Presence { return w.sees }
	w.loop.Author = func(a Action) (Author, error) { return Author{Session: "s-" + a.Item, Agent: a.Agent}, nil }
	w.loop.Take = func(a Action) (string, []string) {
		if a.Schedule == "" {
			return "", nil
		}
		return w.loop.Worker, nil
	}
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		if w.acts != nil && a.Schedule == "steer" {
			by := Actor{Name: "steward", Kind: ledger.KindAgent, Roles: []string{Orchestrator}, StandsIn: &StandsIn{Item: a.Item, Session: "s-" + a.Item, Presence: w.sees}}
			if err := w.acts(by); err != nil {
				t.Error(err)
			}
		}
		return w.agent(ctx, a)
	})
	return w
}

func whenWaiting(when string) string {
	return strings.Replace(steering, daily, when+"when_waiting = true\n", 1)
}

func (w *woken) runs(want int, when string) (last *Run) {
	w.t.Helper()
	w.settle()
	_, state := w.fold()
	got := 0
	for _, id := range state.Order {
		if run := state.Items[id].Run; run != nil && run.Schedule == "steer" {
			got, last = got+1, run
		}
	}
	if got != want {
		w.t.Fatalf("%s there are %d runs, want %d; the last is %+v", when, got, want, last)
	}
	return last
}

func (w *woken) startedFor(run *Run, what ...string) {
	w.t.Helper()
	if !slices.Equal(run.Because, what) {
		w.t.Fatalf("%s was started for %q and not for %q", run.Item, run.Because, what)
	}
}

func (w *woken) byHand() {
	w.t.Helper()
	_, err := w.book.StartSchedule("steer", "", nil, w.newID, keeper, w.sees)
	w.must(err)
}

func (w *woken) stuckAgain(id string) {
	w.t.Helper()
	w.must(w.book.Move(id, "backlog", "", "again", owner))
	w.pass(time.Minute)
	w.must(w.book.Move(id, "blocked", "", "stuck", owner))
}

func TestAScheduleWithoutTheKeyIsNotStartedByWhatWaits(t *testing.T) {
	t.Parallel()
	for flow, want := range map[string]int{steering: 0, whenWaiting(daily): 1} {
		w := newWoken(t, flow)
		w.stopped("sto_1")
		w.runs(want, "with an item that waits")
	}
}

func TestWhateverWaitsForTheOrchestratorStartsARun(t *testing.T) {
	t.Parallel()
	number := func(n uint64) string { return strconv.FormatUint(n, 10) }
	offered := []string{"factory.toml", `start = "auto"`, `start = "orchestrator"`, "delivery.toml", `start = "backlog"`, `start = "approved"`, "delivery.toml", `needs = ["unit", "review"]`, ""}
	for name, c := range map[string]struct {
		changes []string
		comes   func(*woken) string
	}{
		"an item": {nil, func(w *woken) string { w.stopped("sto_1"); return "sto_1" }},
		"an action": {nil, func(w *woken) string {
			w.create("sto_1", Created{})
			return number(w.asked("sto_1", toDecide()))
		}},
		"a message of a person": {nil, func(w *woken) string {
			w.create("sto_1", Created{})
			return number(w.tells("sto_1"))
		}},
		"a message from outside": {nil, func(w *woken) string {
			w.create("sto_1", Created{Origin: Origin{Source: "mail", Name: "eve@shop.example"}})
			return number(w.receives("sto_1", mail("m-1", "is it there")))
		}},
		"a blocker": {nil, func(w *woken) string { return number(w.raisesAs(orchestrator, blockerOn(""), 0)) }},
		"a limit":   {nil, func(w *woken) string { return number(w.raisesAs(orchestrator, limitOn(""), 0)) }},
		"a failed schedule": {nil, func(w *woken) string {
			ids, err := w.book.StartSchedule("tend", "", nil, w.newID, keeper)
			w.must(err)
			w.reports[""] = []Report{{Verdict: Failed, Reason: "the disk is full"}}
			return ids[0]
		}},
		"a queue": {offered, func(w *woken) string { w.create("sto_1", Created{}); return "release" }},
		"an item without its files": {nil, func(w *woken) string {
			w.create("sto_1", Created{})
			w.sees.Lacks = []Matter{{What: "sto_1", Item: "sto_1", Title: "waits for its files", Since: w.now()}}
			return "sto_1"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWoken(t, whenWaiting(daily), c.changes...)
			w.pass(time.Minute)
			w.runs(0, "before anything waits")
			what := c.comes(w)
			w.startedFor(w.runs(1, "once it waits"), what)
			w.pass(time.Minute)
			w.runs(1, "a minute later")
		})
	}
}

func TestWhatWaitsStartsARunBesideASessionOnlyOnceItHasWaited(t *testing.T) {
	t.Parallel()
	w := newWoken(t, whenWaiting(daily))
	w.sees.There = true
	w.stopped("sto_1")
	w.pass(time.Hour)
	w.runs(0, "when it has waited no longer than the session may take")
	w.pass(time.Minute)
	w.startedFor(w.runs(1, "when it has waited longer"), "sto_1")

	w.stopped("sto_2")
	w.pass(30 * time.Minute)
	w.must(w.book.BeginOn("sto_2", orchestrator))
	w.pass(31 * time.Minute)
	w.runs(1, "while the session has begun on it")
	w.must(w.book.Leave("sto_2", orchestrator))
	w.startedFor(w.runs(2, "once the session has left it"), "sto_2")

	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Move(id, "backlog", "", "again", owner))
	}
	w.stopped("sto_3")
	w.byHand()
	if run := w.runs(3, "started by hand"); !run.Nothing() {
		t.Fatalf("the run ended as %+v", run)
	}
	w.pass(61 * time.Minute)
	w.startedFor(w.runs(4, "when it has waited longer, after a run without an agent"), "sto_3")
}

func TestWhatARunLeftWaitingStartsNoOther(t *testing.T) {
	t.Parallel()
	w := newWoken(t, whenWaiting(daily))
	w.stopped("sto_1")
	w.runs(1, "once it waits")
	w.pass(time.Hour)
	w.runs(1, "an hour after a run left it")

	w.must(w.book.HoldSchedule("steer", "wait", keeper))
	w.stopped("sto_2")
	w.byHand()
	w.runs(2, "started by hand")
	w.must(w.book.UnholdSchedule("steer", keeper))
	w.pass(time.Minute)
	w.runs(2, "after a run by hand left it")

	w.pass(24 * time.Hour)
	w.stopped("sto_3")
	w.startedFor(w.runs(3, "at the time of the schedule"))
	w.pass(time.Minute)
	w.runs(3, "after a run by the time left it")

	w.acts = func(by Actor) error {
		w.pass(time.Minute)
		for _, to := range []string{"backlog", "blocked"} {
			if err := w.book.Move("sto_1", to, "", "it stays", by); err != nil {
				return err
			}
		}
		if _, err := w.book.Ask("sto_2", *toDecide(), by); err != nil {
			return err
		}
		_, err := w.book.Raise(limitOn(""), 0, by)
		return err
	}
	w.stuckAgain("sto_1")
	w.startedFor(w.runs(4, "when the same item is stuck again"), "sto_1")
	w.acts = nil
	w.pass(time.Minute)
	w.runs(4, "after the agent changed, asked and raised something and left it")
	w.pass(24 * time.Hour)
	w.startedFor(w.runs(5, "at the next time of the schedule"))
}

func TestAScheduleThatKeepsFailingDoesNotStartItselfAgain(t *testing.T) {
	t.Parallel()
	w := newWoken(t, whenWaiting(daily))
	fails := func(Actor) error {
		w.pass(time.Minute)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.reports[""] = []Report{{Verdict: Failed, Reason: "the disk is full"}}
		return nil
	}
	w.acts = fails
	w.byHand()
	w.runs(2, "after its first failure")
	w.pass(time.Hour)
	w.runs(2, "after the failure of the run that this started")
	w.acts = nil
	w.byHand()
	w.runs(3, "after a run that passed")
	w.acts = fails
	w.byHand()
	w.runs(5, "after a new failure")
}

func TestWhatComesWhileARunGoesStartsOneRunAfterIt(t *testing.T) {
	t.Parallel()
	w := newWoken(t, whenWaiting(daily))
	for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
		w.create(id, Created{})
	}
	during := func(steps ...string) {
		w.acts = func(Actor) error {
			w.acts = nil
			for _, to := range steps {
				w.pass(time.Minute)
				for _, id := range []string{"sto_2", "sto_3", "sto_4"} {
					if err := w.book.Move(id, to, "", "as told", owner); err != nil {
						return err
					}
				}
			}
			time.Sleep(10 * w.loop.Every)
			w.pass(time.Minute)
			return nil
		}
	}
	during("blocked")
	w.stopped("sto_1")
	last := w.runs(2, "after the run in which three came")
	w.startedFor(last, "sto_2", "sto_3", "sto_4")
	if first := w.item("tsk_00000001").Run; last.Began.Before(first.Ended) {
		t.Errorf("the second run began at %s, and the first ended at %s", last.Began, first.Ended)
	}
	during("backlog", "blocked", "backlog")
	w.stuckAgain("sto_1")
	w.startedFor(w.runs(3, "after the run in which three came and were solved"), "sto_1")
}

func TestAScheduleOnHoldIsNotStartedByWhatWaits(t *testing.T) {
	t.Parallel()
	w := newWoken(t, whenWaiting(daily))
	w.must(w.book.HoldSchedule("steer", "wait", keeper))
	w.stopped("sto_1")
	w.pass(time.Hour)
	w.runs(0, "on hold")
	w.must(w.book.UnholdSchedule("steer", keeper))
	w.startedFor(w.runs(1, "after the hold"), "sto_1")
}

func TestTheTimeOfAScheduleGoesOnBesideWhatWaits(t *testing.T) {
	t.Parallel()
	for when, first := range map[string]time.Duration{daily: 24 * time.Hour, "at = \"12:00\"\nzone = \"UTC\"\n": 3 * time.Hour} {
		w := newWoken(t, whenWaiting(when))
		due := w.now().Add(first)
		next := func(want time.Time) {
			t.Helper()
			applied, state := w.fold()
			if row := Schedules(applied, state, w.now(), nil, nil)[0]; !row.Next.Equal(want) {
				t.Fatalf("%s: the next run is at %s, want %s", fmt.Sprintf("%q", when), row.Next, want)
			}
		}
		w.pass(time.Hour)
		w.stopped("sto_1")
		w.runs(1, "once something waits")
		next(due)
		w.pass(first - time.Hour - time.Minute)
		w.create("sto_2", Created{})
		w.acts = func(Actor) error { w.acts = nil; next(due); w.pass(2 * time.Minute); return nil }
		w.must(w.book.Move("sto_2", "blocked", "", "stuck", owner))
		w.startedFor(w.runs(3, "after a run that went on past the time"))
		next(w.now().Add(24 * time.Hour).Add(map[bool]time.Duration{true: 0, false: -time.Minute}[when == daily]))
	}
}

func TestAnAgentTakesBackWhatHasWaitedLongForTheOperatorAndGoesOnWithIt(t *testing.T) {
	t.Parallel()
	const fresh = "a session is there: an agent begins on it once it has waited for longer than 1h0m0s"
	w := newSteered(t, "delivery.toml", `gates = ["story-shape"]`, `gates = ["editor"]`, "factory.toml", "[gates.editor]\n", "[gates.editor]\norchestrator = true\nquestion = \"Is it well?\"\nyes = \"It goes on.\"\nno = \"It goes back.\"\n")
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_5"} {
		w.create(id, Created{Revision: Revision{ID: "r"}})
	}
	w.stopped("sto_4")
	w.must(w.book.Do(w.starting("sto_2", "editor"), satelle, ""))
	passed, gate := w.asked("sto_1", toDecide()), w.question("sto_2").ID
	blocker := w.raisesAs(keeper, blockerOn(""), 0)
	w.pass(2 * time.Hour)
	w.must(w.book.Release(passed, "the budget", orchestrator))
	w.must(w.book.Release(gate, "yes It is well.", orchestrator))
	w.asks("sto_3", toDecide())
	w.asks("sto_4", toDecide())
	w.must(w.book.AskAbout(blocker, *toDo(), orchestrator))
	own, parked := w.called("sto_3").ID, w.called("sto_4").ID
	all := []uint64{passed, gate, own, parked, blocker}
	by := w.steward(true)
	w.pass(time.Hour)
	for _, action := range all {
		w.refused(w.book.Recall(action, wrongly, by), "has waited for the operator since ")
		w.refused(w.book.Recall(action, wrongly, by), fresh)
	}
	w.pass(time.Minute)
	for _, action := range all {
		w.must(w.book.Recall(action, wrongly, by))
	}
	held := "steward, the agent of " + by.StandsIn.Item + ", acts as the orchestrator and has begun on "
	w.refused(w.book.Reply(passed, "1", "it is dear", orchestrator), held)
	w.refused(w.book.Move("sto_4", "backlog", "", "again", orchestrator), held)
	w.refused(w.book.Resolve(blocker, "installed", orchestrator), held)

	w.must(w.book.Reply(passed, "1", "it is dear", by))
	w.must(w.book.Reply(gate, "yes", "it is well", by))
	_, err := w.book.Ask("sto_3", *toDo(), by)
	w.must(err)
	w.must(w.book.Move("sto_4", "backlog", "", "again", by))
	w.must(w.book.Resolve(blocker, "installed", by))

	message := w.tells("sto_5")
	w.asks("sto_5", toDecide())
	w.pass(2 * time.Hour)
	w.must(w.book.BeginOn(strconv.FormatUint(message, 10), orchestrator))
	w.refused(w.book.Recall(w.called("sto_5").ID, wrongly, by), "a session, conductor, has begun on ")
	w.refused(w.book.Recall(w.called("sto_5").ID, wrongly, Actor{Name: "coder", Kind: ledger.KindAgent}), "coder is neither")
}
