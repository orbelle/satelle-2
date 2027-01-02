package engine

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var keeper = Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"owner", "editor", Orchestrator}}

func startingAt(t *testing.T, step string, changes ...string) *Set {
	t.Helper()
	return loaded(t, edited(t, append([]string{"delivery.toml", `start = "backlog"`, `start = "` + step + `"`}, changes...)...))
}

func (w *world) pause(id string) {
	w.t.Helper()
	w.must(w.book.Pause(id, "", time.Time{}, "not now", keeper))
}

func (w *world) unpause(id string) {
	w.t.Helper()
	w.must(w.book.Unpause(id, "now", keeper))
}

func (w *world) aside(id string) (Aside, bool) {
	w.t.Helper()
	applied, state := w.fold()
	return SetAside(applied, state, id)
}

func (w *world) kinds(id string) (kinds []Kind) {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	for _, a := range due {
		if a.Item == id {
			kinds = append(kinds, a.Kind)
		}
	}
	return kinds
}

func (w *world) waits(id, want string) {
	w.t.Helper()
	if due := w.due(KindWait, id); len(due) != 1 || due[0].Reason != want || len(w.kinds(id)) != 1 {
		w.t.Fatalf("%+v, want one wait that says %q", due, want)
	}
}

func TestAC1AParkedStepSaysForWhomItsItemsWait(t *testing.T) {
	t.Parallel()
	for word, want := range map[string]string{"": ForPerson, ForPerson: ForPerson, ForOrchestrator: ForOrchestrator, ForHold: ForHold} {
		line := ""
		if word != "" {
			line = "\nfor = \"" + word + "\""
		}
		set := loaded(t, edited(t, "delivery.toml", "park = true", "park = true"+line))
		if _, err := Check(set); err != nil {
			t.Fatal(err)
		}
		w := newWorld(t, set)
		w.create("sto_1", Created{})
		if _, is := w.aside("sto_1"); is {
			t.Errorf("%q: a story at work is set aside", word)
		}
		w.must(w.book.Move("sto_1", "blocked", "", "the process is at fault", owner))
		got, is := w.aside("sto_1")
		if !is || got.For != want || got.OnHold || got.Since.IsZero() != (word == "") {
			t.Errorf("%q gives %+v %v", word, got, is)
		}
		w.waits("sto_1", "set aside from backlog: the process is at fault")
	}
}

func TestAC1AForThatCannotBeIsRefused(t *testing.T) {
	for want, change := range map[string][]string{
		`step blocked: for is "nobody", not person, orchestrator or hold`:                 {"park = true", "park = true\nfor = \"nobody\""},
		"step plan: it has for, and only a parked step says for whom its items wait":      {`agent = "planner"`, "agent = \"planner\"\nfor = \"person\""},
		"step cancelled: it has for, and only a parked step says for whom its items wait": {"[steps.cancelled]", "[steps.cancelled]\nfor = \"hold\""},
	} {
		if _, err := Check(loaded(t, edited(t, "delivery.toml", change[0], change[1]))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

func TestAC3AStoryIsPutOnHoldFromEveryStepThatIsNotAnEnd(t *testing.T) {
	t.Parallel()
	steps := loaded(t, factoryDir).Workflows["delivery"].Steps
	for _, step := range slices.Sorted(maps.Keys(steps)) {
		if steps[step].End {
			continue
		}
		start := step
		if steps[step].Park {
			start = "plan"
		}
		w := newWorld(t, startingAt(t, start))
		w.create("sto_1", Created{})
		r, err := w.Revision(t.Context(), "sto_1")
		w.must(err)
		w.must(w.book.Revise("sto_1", r, satelle))
		if steps[step].Park {
			w.must(w.book.Move("sto_1", step, "", "stop", owner))
		}
		w.rests(step, step)
	}
}

func (w *world) rests(what, step string) {
	w.t.Helper()
	before, was := w.item("sto_1"), w.kinds("sto_1")
	w.pause("sto_1")
	w.waits("sto_1", "on hold until it is taken off: not now")
	if got, is := w.aside("sto_1"); !is || got.For != ForHold || !got.OnHold || !got.Since.Equal(w.now()) {
		w.t.Errorf("%s: %+v %v", what, got, is)
	}
	w.settle()
	w.unpause("sto_1")
	after := w.item("sto_1")
	if after.Step != step || after.Visit != before.Visit || after.Prior != before.Prior || after.EnteredBy != before.EnteredBy || !slices.Equal(w.kinds("sto_1"), was) {
		w.t.Errorf("%s: it goes on at %s with %v due, and was at %s with %v", what, after.Step, w.kinds("sto_1"), before.Step, was)
	}
}

func TestAC3AStoryInAQueueCarriedOrBeingMovedIsPutOnHold(t *testing.T) {
	t.Parallel()
	queued := func(changes ...string) *world {
		w := newWorld(t, startingAt(t, "approved", append([]string{"delivery.toml", "needs = [\"unit\", \"review\"]\n", "", "factory.toml", `wait = "15m"`, ""}, changes...)...))
		w.create("sto_1", Created{})
		return w
	}
	w := queued("factory.toml", "min = 1", "min = 2")
	w.create("sto_2", Created{})
	w.must(w.book.Pause("sto_2", "", time.Time{}, "not now", keeper))
	if due := w.due(KindEarly, ""); len(due) != 1 || len(due[0].Carries) != 1 {
		t.Fatalf("the queue counts a story on hold: %+v", due)
	}
	w.rests("in a queue", "approved")

	w = queued()
	task := w.due(KindTask, "")[0]
	task.Item = "tsk_1"
	w.must(w.book.Do(task, satelle, ""))
	w.waits("sto_1", "carried by tsk_1")
	w.pause("sto_1")
	if it, task := w.item("sto_1"), w.item("tsk_1"); it.Task != "" || len(task.Carries) != 0 {
		t.Fatalf("the task keeps it: %+v %+v", it, task)
	}
	w.unpause("sto_1")
	w.waits("sto_1", "waits in queue release")

	w = newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	w.pause("sto_1")
	w.waits("sto_1", "on hold until it is taken off: not now")
	w.unpause("sto_1")
	w.settle()
	w.at("sto_1", "cancelled")
}

func TestAC3WhatStandsForTheRevisionIsKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.until("sto_1", "approval")
	w.settle()
	before, seen, tests := w.item("sto_1"), len(w.seen), w.ran("test")
	if len(before.Open) != 1 || before.Results["review#0"].Verdict != Passed {
		t.Fatalf("%+v", before)
	}
	w.pause("sto_1")
	w.settle()
	w.pass(time.Hour)
	w.unpause("sto_1")
	w.settle()
	after := w.item("sto_1")
	if len(w.seen) != seen || w.ran("test") != tests || after.Results["review#0"].Seq != before.Results["review#0"].Seq || after.Results["unit#0"].Seq != before.Results["unit#0"].Seq {
		t.Fatalf("what had passed ran again: %s", w.history("sto_1"))
	}
	w.must(w.book.Finish(after.Open["owner#0"].Answer(Passed, "agreed"), owner))
	w.until("sto_1", "done")

	w = newWorld(t, startingAt(t, "plan"))
	w.create("sto_1", Created{})
	w.must(w.book.Revise("sto_1", Revision{ID: "one"}, satelle))
	plan := w.due(KindAgent, "sto_1")[0]
	w.must(w.book.Do(plan, satelle, "host-1"))
	w.must(w.book.Finish(plan.Answer(Passed, "a plan"), satelle))
	w.pause("sto_1")
	w.unpause("sto_1")
	if kinds := w.kinds("sto_1"); !slices.Equal(kinds, []Kind{KindCold}) {
		t.Fatalf("after work that passed, %v is due", kinds)
	}
}

func TestAC3WhoMayHoldAndWhatIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "approved", "delivery.toml", "needs = [\"unit\", \"review\"]\n", "", "factory.toml", `wait = "15m"`, ""))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Workflow: "article"})
	hold := func(id, reason string, by Actor) error { return w.book.Pause(id, "", time.Time{}, reason, by) }
	another := Actor{Name: "agent", Kind: ledger.KindAgent}
	w.refused(hold("sto_1", "why", another), "by a person of the factory or the orchestrator, and agent is neither")
	w.refused(hold("sto_1", "", keeper), "a hold needs a reason")
	w.refused(hold("sto_9", "why", keeper), "there is no item sto_9")
	w.refused(w.book.Unpause("sto_1", "", keeper), "sto_1 is not on hold")
	w.must(hold("sto_1", "why", orchestrator))
	w.refused(hold("sto_1", "why", keeper), "sto_1 is already on hold")
	w.refused(w.book.Unpause("sto_1", "", another), "by a person of the factory or the orchestrator, and agent is neither")
	w.refused(w.book.Move("sto_1", "blocked", "", "", keeper), "sto_1 is on hold: take it off first")
	w.refused(w.book.Adopt("sto_1", "plan", "", keeper), "sto_1 is on hold: take it off first")
	applied, state := w.fold()
	if ways := Routes(applied, state, "sto_1", keeper); len(ways) != 1 || ways[0].To != "cancelled" {
		t.Errorf("for a story on hold these moves are offered: %+v", ways)
	}
	w.must(w.book.Unpause("sto_1", "", keeper))
	task := w.due(KindTask, "")[0]
	task.Item = "tsk_1"
	w.must(w.book.Do(task, satelle, ""))
	w.refused(hold("tsk_1", "why", keeper), "tsk_1 is a task")
	w.must(w.book.Move("sto_2", "dropped", "", "", keeper))
	w.refused(hold("sto_2", "why", keeper), "sto_2 ended at dropped")
}

func TestAC3TheTimeOnHoldIsNotOfTheStepsLimit(t *testing.T) {
	t.Parallel()
	for what, w := range map[string]*world{
		"a step with work": newWorld(t, startingAt(t, "plan", "delivery.toml", `agent = "planner"`, "limit = \"1h\"\nagent = \"planner\"")),
		"an idle step":     newWorld(t, startingAt(t, "backlog", "delivery.toml", "gates = [\"story-shape\"]\npass = \"plan\"", `limit = "1h"`)),
		"a queue": newWorld(t, startingAt(t, "approved", "delivery.toml", `needs = ["unit", "review"]`, `limit = "1h"`,
			"factory.toml", "min = 1", "min = 2")),
	} {
		w.create("sto_1", Created{})
		w.must(w.book.Revise("sto_1", Revision{ID: "one"}, satelle))
		if due := w.due(KindAgent, "sto_1"); len(due) != 0 {
			w.must(w.book.Do(due[0], satelle, "host-1"))
		}
		stuck := func() bool { return len(w.due(KindMove, "sto_1")) != 0 }
		w.pass(40 * time.Minute)
		for range 2 {
			w.pause("sto_1")
			w.pass(5 * time.Hour)
			w.unpause("sto_1")
		}
		w.pass(19 * time.Minute)
		if stuck() {
			t.Errorf("%s: the time on hold is counted: %+v", what, w.due(KindMove, "sto_1"))
		}
		w.pass(time.Minute)
		if !stuck() {
			t.Errorf("%s: its own hour never ends: %v", what, w.kinds("sto_1"))
		}
	}
}

func TestAC4AHoldEndsWhenItsStoryEnds(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"done", "cancelled"} {
		w := newWorld(t, loaded(t, factoryDir))
		w.create("sto_1", Created{})
		w.create("sto_2", Created{})
		w.must(w.book.Pause("sto_1", "sto_2", time.Time{}, "the same files", keeper))
		w.waits("sto_1", "on hold until sto_2 ends, which is at backlog: the same files")
		if end == "cancelled" {
			w.must(w.book.Move("sto_2", end, "", "", owner))
		}
		w.until("sto_2", end)
		w.settle()
		if it := w.item("sto_1"); it.Paused != nil || it.Step == "backlog" {
			t.Errorf("%s: it does not go on by itself: %+v", end, it)
		}
		if h := w.history("sto_1"); !strings.Contains(h, OpUnpaused) || !strings.Contains(h, "sto_2 ended at "+end) {
			t.Error(h)
		}
	}
}

func TestAC4AHoldEndsAtItsTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.must(w.book.Pause("sto_1", "", w.now().Add(time.Hour), "closed", keeper))
	w.pass(time.Hour - time.Nanosecond)
	w.settle()
	w.waits("sto_1", "on hold until 2026-12-22T10:00:00Z: closed")
	w.pass(time.Nanosecond)
	if kinds := w.kinds("sto_1"); !slices.Equal(kinds, []Kind{KindGoOn}) {
		t.Fatal(kinds)
	}
	w.settle()
	if it := w.item("sto_1"); it.Paused != nil || it.Step == "backlog" {
		t.Fatalf("%+v", it)
	}
}

func TestAC4AHoldThatCouldNeverEndIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Workflow: "article"})
	w.must(w.book.Move("sto_2", "dropped", "", "", owner))
	never := time.Time{}
	w.refused(w.book.Pause("sto_1", "sto_9", never, "why", keeper), "there is no item sto_9 to wait for")
	w.refused(w.book.Pause("sto_1", "sto_1", never, "why", keeper), "sto_1 cannot wait for itself")
	w.refused(w.book.Pause("sto_1", "sto_2", never, "why", keeper), "sto_2 has already ended at dropped")
	w.refused(w.book.Pause("sto_1", "", w.now(), "why", keeper), "2026-12-22T09:00:00Z has already passed")
	w.refused(w.book.Pause("sto_1", "sto_2", w.now().Add(time.Hour), "why", keeper), "not for both")
}

func TestAC5AStoryOnHoldIsNotCountedAndIsShownBesideTheLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", "[depends]", tight, "delivery.toml", "park = true", "park = true\nfor = \"hold\"")))
	w.create("sto_1", Created{})
	const full = "waiting to start: 1, limit: 1, finished in the last 24h0m0s: 0"
	w.refused(w.book.Create("sto_2", Created{}, owner), full+"; try again")
	w.pause("sto_1")
	w.create("sto_2", Created{})
	if i := w.intake(); i.Waiting != 1 || i.OnHold != 1 || i.String() != full+", on hold: 1" {
		t.Fatalf("%+v: %s", i, i)
	}
	w.refused(w.book.Create("sto_3", Created{}, owner), full+", on hold: 1; try again")
	w.must(w.book.Move("sto_2", "blocked", "", "later", owner))
	if i := w.intake(); i.Waiting != 0 || i.OnHold != 2 {
		t.Fatalf("a parked step for a hold is not in the number: %+v", i)
	}
	w.unpause("sto_1")
	if i := w.intake(); i.Waiting != 1 || i.OnHold != 1 {
		t.Fatalf("%+v", i)
	}
}

func TestAC6WhatRunsEndsWhenTheStoryIsPutOnHold(t *testing.T) {
	t.Parallel()
	for kind, workflow := range map[Kind]string{KindCommand: "delivery", KindAgent: "delivery", KindCold: "delivery", KindAsk: "article"} {
		w := newWorld(t, loaded(t, edited(t, "article.toml", `gates = ["editor", "legal"]`, `gates = [["editor", "legal"]]`)))
		w.create("sto_1", Created{Workflow: workflow})
		real := w.loop.Runners[kind]
		started, stopped := make(chan Action, 1), make(chan Action, 1)
		w.loop.Runners[kind] = fake(func(ctx context.Context, a Action) Report {
			started <- a
			<-ctx.Done()
			stopped <- a
			return Report{Verdict: Passed, Session: "late", Family: "second"}
		})
		ended := make(chan error, 1)
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		go func() { ended <- w.loop.Settle(ctx) }()
		var a Action
		select {
		case a = <-started:
		case err := <-ended:
			t.Fatalf("no %s ever ran: %v\n%s", kind, err, w.history("sto_1"))
		}
		w.pause("sto_1")
		<-stopped
		w.must(<-ended)
		if it := w.item("sto_1"); len(it.Open) != 0 || it.Step != a.Step {
			t.Errorf("%s: %+v", kind, it)
		}
		if !strings.Contains(w.history("sto_1"), "came too late to count") {
			t.Errorf("%s: the late result is not refused: %s", kind, w.history("sto_1"))
		}
		w.refused(w.book.Finish(a.Answer(Passed, ""), satelle), "is not under way")
		w.loop.Runners[kind] = real
		w.unpause("sto_1")
		w.settle()
		if h := w.history("sto_1"); !strings.Contains(h, `"Attempt":2`) {
			t.Errorf("%s: no new attempt starts: %s", kind, h)
		}
	}

	w := newWorld(t, loaded(t, edited(t, "article.toml", `gates = ["editor", "legal"]`, `gates = [["editor", "legal"]]`)))
	w.create("sto_1", Created{Workflow: "article"})
	w.settle()
	open := w.item("sto_1").Open
	if len(open) != 2 || !open["legal#0"].Asked {
		t.Fatalf("%+v", open)
	}
	w.pause("sto_1")
	w.settle()
	w.refused(w.book.Finish(open["editor#0"].Answer(Passed, "good"), owner), "gate editor of sto_1 is not under way")
	w.refused(w.book.Finish(open["legal#0"].Answer(Passed, "good"), satelle), "gate legal of sto_1 is not under way")
	w.unpause("sto_1")
	w.settle()
	if now := w.item("sto_1").Open; len(now) != 2 || now["editor#0"].Attempt != 2 || now["legal#0"].Attempt != 2 {
		t.Fatalf("%+v", now)
	}
}

func (w *world) endsHold(id string) (lifted, moved Action) {
	w.t.Helper()
	events := w.of(id)
	i := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Operation == OpUnpaused })
	if i < 0 || i+1 == len(events) || events[i+1].Operation != OpMoved || events[i+1].Sequence != events[i].Sequence+1 {
		w.t.Fatalf("the hold does not end with the move\n%s", w.history(id))
	}
	w.must(with(events[i], func(a Action) { lifted = a }))
	w.must(with(events[i+1], func(a Action) { moved = a }))
	return lifted, moved
}

func (w *world) onlyRan(id, gate string) {
	w.t.Helper()
	events := w.of(id)
	held := slices.IndexFunc(events, func(e ledger.Event) bool { return e.Operation == OpPaused })
	for _, e := range events[held:] {
		if e.Operation == OpStarted {
			w.must(with(e, func(a Action) {
				if a.Gate != gate || gate == "" {
					w.t.Errorf("work of the story started: %s", e.Evidence)
				}
			}))
		}
	}
}

func TestAStoryOnHoldIsMovedToAnEndAtOnceWhereTheRouteHasNoGate(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Workflow: "article"})
	w.pause("sto_1")
	w.must(w.book.Move("sto_1", "dropped", "", "nobody reads it", owner))
	if it := w.item("sto_1"); !it.Ended || it.Step != "dropped" || it.Paused != nil {
		t.Fatalf("%+v", it)
	}
	if lifted, moved := w.endsHold("sto_1"); lifted.Reason != "nobody reads it" || moved.Reason != lifted.Reason || lifted.By != owner.Name || moved.By != owner.Name {
		t.Errorf("the hold ends with %+v and the move is %+v", lifted, moved)
	}
	w.settle()
	w.onlyRan("sto_1", "")

	w.create("sto_2", Created{})
	w.pause("sto_2")
	w.refused(w.book.Move("sto_2", "cancelled", "", "not needed", bystander), "is for owner or orchestrator, and bo is not one")
	w.waits("sto_2", "on hold until it is taken off: not now")
}

func TestOnlyTheGatesOfAMoveToAnEndRunForAStoryOnHold(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		gate  string
		after string
		until time.Duration
	}{
		"until a time":             {gate: "cancel-review", until: time.Hour},
		"until another story ends": {gate: "cancel-review", after: "sto_2"},
		"a person is asked":        {gate: "editor", until: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, startingAt(t, "plan", "delivery.toml", `gates = ["cancel-review"]`, `gates = ["`+c.gate+`"]`))
			w.create("sto_1", Created{})
			w.read("sto_1")
			if kinds := w.kinds("sto_1"); !slices.Equal(kinds, []Kind{KindAgent}) {
				t.Fatalf("before the hold %v is due", kinds)
			}
			var until time.Time
			if c.until != 0 {
				until = w.now().Add(c.until)
			} else {
				w.create(c.after, Created{Workflow: "article"})
			}
			w.must(w.book.Pause("sto_1", c.after, until, "not now", keeper))
			w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
			only := func(when string) {
				t.Helper()
				due, err := w.book.Due()
				w.must(err)
				for _, a := range due {
					if a.Item == "sto_1" && a.Gate != c.gate {
						t.Errorf("%s %s is due: %+v", when, a.Kind, a)
					}
				}
			}
			only("after the request")
			a := w.startsGate("sto_1", c.gate)
			if c.after != "" {
				w.must(w.book.Move(c.after, "dropped", "", "", owner))
			}
			w.pass(2 * c.until)
			only("once the hold could end")
			if it := w.item("sto_1"); it.Paused == nil {
				t.Error("the hold ended before its gate had passed")
			}
			if a.Kind == KindPerson {
				w.must(w.book.Finish(a.Answer(Passed, "agreed"), owner))
			} else {
				w.end(a, Passed)
			}
			w.settle()
			w.at("sto_1", "cancelled")
			w.endsHold("sto_1")
			w.onlyRan("sto_1", c.gate)
		})
	}
}

func TestAMoveToAnEndReplacesTheOneThatAHoldStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "plan"))
	w.create("sto_1", Created{})
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	w.pause("sto_1")
	w.settle()
	w.waits("sto_1", "on hold until it is taken off: not now")
	w.must(w.book.Move("sto_1", "cancelled", "", "still not needed", owner))
	w.refused(w.book.Move("sto_1", "cancelled", "", "again", owner), "is already being judged")
	w.settle()
	w.at("sto_1", "cancelled")
	if _, moved := w.endsHold("sto_1"); moved.Reason != "still not needed" {
		t.Errorf("it was moved because of %q", moved.Reason)
	}
}

func TestAStoryStaysOnHoldAsItWasWhenAGateRefusesItsEnd(t *testing.T) {
	t.Parallel()
	for _, after := range []string{"", "sto_2"} {
		w := newWorld(t, startingAt(t, "plan"))
		w.create("sto_1", Created{})
		w.read("sto_1")
		until, says := time.Time{}, "sto_2 ends, which is at draft"
		if after == "" {
			until = w.now().Add(time.Hour)
			says = until.Format(time.RFC3339)
		} else {
			w.create(after, Created{Workflow: "article"})
		}
		w.must(w.book.Pause("sto_1", after, until, "not now", keeper))
		before := *w.item("sto_1").Paused
		w.pass(time.Minute)
		w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
		w.end(w.startsGate("sto_1", "cancel-review"), Failed)
		w.does(KindDecline, "sto_1")
		it := w.item("sto_1")
		if it.Paused == nil || it.Step != "plan" || it.Request != nil {
			t.Fatalf("after the no it is %+v", it)
		}
		now := *it.Paused
		now.Leaving = before.Leaving
		if now != before {
			t.Errorf("the hold was %+v and is %+v", before, now)
		}
		w.waits("sto_1", "on hold until "+says+": not now; its last move was declined: "+it.Declined)
		if !strings.Contains(it.Declined, "cancel-review failed") {
			t.Errorf("it was declined because of %q", it.Declined)
		}
		w.onlyRan("sto_1", "cancel-review")
		if after != "" {
			w.must(w.book.Move(after, "dropped", "", "", owner))
		}
		w.pass(time.Hour)
		if kinds := w.kinds("sto_1"); !slices.Equal(kinds, []Kind{KindGoOn}) {
			t.Errorf("at the end of its hold %v is due", kinds)
		}
	}
}

func TestAHoldNeedsAnEndWhereAllItemsHaveATime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, nil))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.poem(id, "")
	}
	w.pause("sto_1")
	w.unpause("sto_1")
	_, err := w.book.Apply(poems(t, after("", time.Hour)), owner)
	w.must(err)
	w.refused(w.book.Pause("sto_1", "", time.Time{}, "not now", keeper), "a hold needs an end: give it a time with --until, or the story that it waits for")
	w.holdOn("sto_1", "sto_3", time.Time{})
	w.holdOn("sto_2", "", w.now().Add(time.Hour))
	if one, two := w.item("sto_1").Paused, w.item("sto_2").Paused; one == nil || two == nil {
		t.Errorf("with an end they are held as %+v and %+v", one, two)
	}
}
