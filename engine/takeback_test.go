package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) given(id, answer string) (event uint64) {
	w.t.Helper()
	w.must(w.book.Reply(w.called(id).ID, answer, "", owner))
	given := w.item(id).Given
	return given[len(given)-1].Event
}

func (w *world) back(answer uint64) {
	w.t.Helper()
	_, err := w.book.TakeBack(answer, "a wrong click", owner)
	w.must(err)
}

func (w *world) keepsAnswer(answer uint64, want string) {
	w.t.Helper()
	_, err := w.book.TakeBack(answer, "", owner)
	w.refused(err, want)
}

func (w *world) of(id string) (events []ledger.Event) {
	all, _ := w.store.Read(0)
	return slices.DeleteFunc(all, func(e ledger.Event) bool { return e.Subject != id })
}

func (w *world) starting(id, gate string) Action {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Item == id && a.Gate == gate && a.begins() })
	if i < 0 {
		w.t.Fatalf("%q is not due for %s: %+v", gate, id, due)
	}
	return due[i]
}

func (w *world) startsGate(id, gate string) Action {
	w.t.Helper()
	a := w.starting(id, gate)
	w.must(w.book.Do(a, satelle, w.loop.Worker))
	return a
}

func (w *world) read(id string) {
	w.t.Helper()
	at, err := w.Revision(w.t.Context(), id)
	w.must(err)
	w.must(w.book.Revise(id, at, satelle))
}

func (w *world) does(kind Kind, id string) {
	w.t.Helper()
	due := w.due(kind, id)
	if len(due) == 0 {
		w.t.Fatalf("no %s is due\n%s", kind, w.history(id))
	}
	w.must(w.book.Do(due[0], satelle, w.loop.Worker))
}

func atCode(t *testing.T) (*world, string) {
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	return w, "sto_1"
}

func inRelease(t *testing.T) (*world, string) {
	w := newWorld(t, manned(loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`))))
	w.create("sto_1", Created{})
	w.settle()
	a := w.queued(KindOffer)
	w.must(w.book.Start(a, owner))
	return w, a.Item
}

func inRun(t *testing.T) (*world, string) {
	w := keptUp(t, manned(scheduling(t, upkeep+hourly)))
	w.must(w.starts("", nil, keeper))
	return w.world, w.made()[0].ID
}

func TestAnAnswerThatIsTakenBackLeavesTheItemAsItWasForEveryKindOfItem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		open     func(*testing.T) (*world, string)
		call     *Call
		answers  [2]string
		byClient bool
	}{
		"a story at a step with work": {atCode, toDecide(), [2]string{"1", "2"}, false},
		"an answer of an AI client":   {atCode, toDo(), [2]string{"cannot", "done"}, true},
		"a story at a parked step": {func(t *testing.T) (*world, string) {
			w, id := atCode(t)
			w.must(w.book.Move(id, "blocked", "", "wait", owner))
			return w, id
		}, toDo(), [2]string{"cannot", "done"}, false},
		"a task of a queue":   {inRelease, toDecide(), [2]string{"none", "1"}, false},
		"a run of a schedule": {inRun, toDo(), [2]string{"done", "cannot"}, false},
		"a trial": {func(t *testing.T) (*world, string) {
			w := newWorld(t, allows(firstly(startingAt(t, "code")), "aaa", "approval"))
			tried := manned(startingAt(t, "code"))
			tried.Source = "bbb"
			w.try("sto_1", tried, Created{})
			return w, "sto_1"
		}, toDecide(), [2]string{"2", "1"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, id := c.open(t)
			w.read(id)
			w.asks(id, c.call)
			before := w.item(id)
			var answer uint64
			if c.byClient {
				events, _ := w.store.Read(0)
				evidence, err := json.Marshal(reply{ID: before.Call.ID, Answer: c.answers[0]})
				w.must(err)
				events = ledger.Append(events, ledger.Event{At: w.now().Format(time.RFC3339Nano), Actor: "an AI client", ActorKind: ledger.KindAgent, Host: "web",
					Operation: OpReplied, Subject: id, Station: before.Step, Evidence: string(evidence)})
				w.must(w.store.Append(events[len(events)-1:]))
				answer = uint64(len(events))
			} else {
				answer = w.given(id, c.answers[0])
			}
			w.pass(6 * time.Minute)
			had := w.of(id)
			item, err := w.book.TakeBack(answer, "a wrong click", bystander)
			w.must(err)
			now := w.of(id)
			if item != id || len(now) != len(had)+1 || !slices.Equal(now[:len(had)], had) {
				t.Fatalf("it is of %s\n%s", item, w.history(id))
			}
			e := now[len(had)]
			var said takenBack
			w.must(json.Unmarshal([]byte(e.Evidence), &said))
			if e.Operation != OpTakenBack || e.Actor != bystander.Name || e.ActorKind != ledger.KindPerson || e.Host != "host-1" || e.At != w.now().Format(time.RFC3339Nano) ||
				said != (takenBack{before.Call.ID, answer, "a wrong click"}) {
				t.Errorf("the event is %+v", e)
			}
			after := w.item(id)
			if !reflect.DeepEqual(after.Call, before.Call) || !reflect.DeepEqual(after.Replied, before.Replied) || !reflect.DeepEqual(after.Refused, before.Refused) ||
				!reflect.DeepEqual(after.Work, before.Work) || after.Step != before.Step || after.Place != "" {
				t.Errorf("before it was %+v\nand after %+v", before, after)
			}
			w.waits(id, before.Call.awaits())
			w.settle()
			w.pass(100 * time.Hour)
			w.settle()
			if got := w.of(id); len(got) != len(now) {
				t.Fatalf("it goes on without an answer\n%s", w.history(id))
			}
			w.given(id, c.answers[1])
			if r := w.item(id).Replied; r == nil || r.Answer != c.answers[1] {
				t.Fatalf("the second answer is %+v", r)
			}
			if before.Step == "blocked" {
				w.must(w.book.Move(id, Prior, "", "go on", owner))
			}
			step := w.item(id).Step
			w.settle()
			starts := 0
			for _, e := range w.of(id) {
				if e.Operation == OpStarted && e.Station == step {
					w.must(with(e, func(a Action) {
						if a.Gate == "" {
							starts++
						}
					}))
				}
			}
			if starts != 1 {
				t.Errorf("the step started %d times\n%s", starts, w.history(id))
			}
		})
	}
}

func TestAnAnswerCanBeTakenBackUntilWorkBeginsOrTheItemMoves(t *testing.T) {
	t.Parallel()
	flow := func(t *testing.T, step string, changes ...string) (*world, string) {
		w := newWorld(t, manned(startingAt(t, step, changes...)))
		w.create("sto_1", Created{})
		w.read("sto_1")
		return w, "sto_1"
	}
	signOff := func(t *testing.T) (*world, string) {
		w := newWorld(t, manned(loaded(t, edited(t, "article.toml", `start = "draft"`, `start = "sign-off"`, "article.toml", `["editor", "legal"]
pass`, `[["editor", "legal"]]
pass`))))
		w.create("sto_1", Created{Workflow: "article"})
		w.read("sto_1")
		return w, "sto_1"
	}
	const twoSteps = "start = \"first\"\n[steps.first]\ncommand = \"vet\"\npass = \"second\"\n[steps.second]\ncommand = \"vet\"\npass = \"done\"\n"
	small := func(t *testing.T) (*world, string) {
		w := newWorld(t, manned(smallFlow(t, "aaa", twoSteps)))
		w.create("sto_1", Created{})
		return w, "sto_1"
	}
	for name, c := range map[string]struct {
		open func(*testing.T) (*world, string)
		then func(*world, string)
		over string
	}{
		"the work of the step": {atCode, func(w *world, id string) { w.startsGate(id, "") }, "the work of the step began"},
		"work that lapsed since": {atCode, func(w *world, id string) {
			w.startsGate(id, "")
			w.pass(time.Minute)
			w.must(w.book.Lapse(id, "host-1", "it stopped", satelle))
		}, "the work of the step began"},
		"a gate": {func(t *testing.T) (*world, string) { return flow(t, "unit-tests") }, func(w *world, id string) { w.startsGate(id, "unit") }, "gate unit began"},
		"a look at a story that waits": {func(t *testing.T) (*world, string) {
			w := newWorld(t, manned(loaded(t, lookedAt(t))))
			w.waiting("sto_1")
			w.pass(11 * day)
			return w, "sto_1"
		}, func(w *world, id string) {
			w.startsGate(id, "still-wanted")
		}, "gate still-wanted began"},
		"a question that is sent outside": {signOff, func(w *world, id string) { w.startsGate(id, "legal") }, "gate legal began"},
		"a person who answers a gate": {signOff, func(w *world, id string) {
			w.must(w.book.Finish(w.startsGate(id, "editor").Answer(Passed, "I like it"), owner))
		}, "gate editor had its result"},
		"a move": {atCode, func(w *world, id string) { w.must(w.book.Move(id, "blocked", "", "stop", owner)) }, "sto_1 moved to blocked"},
		"a wish to move that is being judged": {atCode, func(w *world, id string) {
			w.read(id)
			w.must(w.book.Move(id, "cancelled", "", "not needed", owner))
			w.startsGate(id, "cancel-review")
		}, "gate cancel-review began"},
		"an adoption at another step": {small, func(w *world, id string) {
			w.applies(manned(smallFlow(w.t, "bbb", "start = \"second\"\n[steps.second]\ncommand = \"vet\"\npass = \"done\"\n")))
			w.must(w.book.Adopt(id, "second", "it is better", owner))
		}, "sto_1 was adopted at second"},
		"words that send it to the start": {func(t *testing.T) (*world, string) {
			w := newWorld(t, manned(loaded(t, inboxLook(t))))
			w.waiting("sto_1")
			return w, "sto_1"
		}, func(w *world, id string) {
			w.must(w.book.Reword(id, Created{Title: "another", Category: "small", Repository: "child"}, owner))
		}, "sto_1 was sent to inbox"},
		"the end of a run": {func(t *testing.T) (*world, string) {
			w := keptUp(t, manned(scheduling(t, upkeep+eachMachine)))
			w.loop.Take = func(Action) (string, []string) { return "", nil }
			w.must(w.starts("host 2", []string{"host 1", "host 2"}, keeper))
			return w.world, w.made()[0].ID
		}, func(w *world, id string) {
			w.settle()
			if !w.item(id).Ended {
				w.t.Fatalf("it goes on\n%s", w.history(id))
			}
		}, "tsk_00000001 ended"},
		"a task that takes it along": {func(t *testing.T) (*world, string) {
			w := newWorld(t, manned(loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`))))
			w.create("sto_1", Created{})
			w.settle()
			return w, "sto_1"
		}, func(w *world, _ string) { w.must(w.book.Start(w.queued(KindOffer), owner)) }, "tsk_00000001 took it along"},
		"another action": {atCode, func(w *world, id string) { w.asks(id, toDo()) }, "action 5 was asked"},
		"a taking back":  {atCode, func(w *world, id string) { w.back(w.item(id).Given[0].Event) }, "ann took it back"},

		"nothing": {atCode, func(*world, string) {}, ""},
		"a hold":  {atCode, func(w *world, id string) { w.pause(id) }, ""},
		"a hold that was taken off": {atCode, func(w *world, id string) {
			w.pause(id)
			w.unpause(id)
		}, ""},
		"an agent at its limit": {atCode, func(w *world, id string) {
			w.must(w.book.await(w.starting(id, ""), "it is at its limit", satelle))
		}, ""},
		"another revision": {atCode, func(w *world, id string) { w.must(w.book.Revise(id, Revision{ID: "another"}, satelle)) }, ""},
		"another description": {atCode, func(w *world, id string) {
			w.must(w.book.Reword(id, Created{Title: "another", Tags: []string{"short"}}, owner))
		}, ""},
		"a wish to move that nobody judges yet": {atCode, func(w *world, id string) {
			w.must(w.book.Move(id, "cancelled", "", "not needed", owner))
		}, ""},
		"an adoption at the same step": {small, func(w *world, id string) {
			w.applies(manned(smallFlow(w.t, "bbb", twoSteps)))
			w.does(KindAdopt, id)
		}, ""},
		"a gate that asks a person": {signOff, func(w *world, id string) { w.startsGate(id, "editor") }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, id := c.open(t)
			w.asks(id, toDecide())
			answer := w.given(id, "1")
			w.pass(time.Hour)
			at := w.now()
			c.then(w, id)
			w.pass(time.Hour)
			if c.over != "" {
				if g := w.item(id).Given[0]; (g.BackBy == owner.Name) != (name == "a taking back") {
					t.Errorf("it was taken back by %q", g.BackBy)
				}
				w.keepsAnswer(answer, fmt.Sprintf("answer %d cannot be taken back: %s at %s", answer, c.over, at.Format(time.RFC3339)))
				return
			}
			w.back(answer)
			if open := w.called(id); open.Title != "Which one" || open.For != ForPerson || w.item(id).Replied != nil {
				t.Errorf("open is %+v", open)
			}
		})
	}
}

func TestOnlyTheLastAnswerOfAnItemCanBeTakenBack(t *testing.T) {
	t.Parallel()
	w, id := atCode(t)
	w.asks(id, toDo())
	first := w.given(id, "done")
	w.asks(id, toDecide())
	second := w.given(id, "1")
	w.keepsAnswer(first, "was asked at")
	w.keepsAnswer(second+1, fmt.Sprintf("there is no answer %d", second+1))
	w.back(second)
	if r := w.item(id).Replied; r == nil || r.Answer != "done" || w.called(id).Title != "Which one" {
		t.Errorf("before the second answer the step had the first, and now %+v", r)
	}
	w.keepsAnswer(second, "ann took it back at")
	w.keepsAnswer(first, "was asked at")
	third := w.given(id, "2")
	w.keepsAnswer(second, "ann took it back at")
	w.back(third)
}

func TestAStartAndATakingBackThatMeetLeaveExactlyOne(t *testing.T) {
	t.Parallel()
	w, _ := atCode(t)
	other := w.another("host-2").Book
	answered := func(id string) (Action, uint64) {
		t.Helper()
		if id != "sto_1" {
			w.create(id, Created{})
		}
		w.asks(id, toDecide())
		answer := w.given(id, "1")
		return w.starting(id, ""), answer
	}
	take := func(answer uint64) error { _, err := other.TakeBack(answer, "", owner); return err }

	start, answer := answered("sto_1")
	w.must(take(answer))
	w.refused(w.book.Do(start, satelle, "host-1"), "is no longer due")
	start, answer = answered("sto_2")
	w.must(w.book.Do(start, satelle, "host-1"))
	w.refused(take(answer), "the work of the step began at")

	w.store.races = 3
	for round := range 40 {
		id := fmt.Sprintf("sto_r%d", round)
		start, answer := answered(id)
		began, back, meet := make(chan error, 1), make(chan error, 1), make(chan struct{})
		go func() { <-meet; began <- w.book.Do(start, satelle, "host-1") }()
		go func() { <-meet; back <- take(answer) }()
		close(meet)
		started, taken := <-began, <-back
		lost := started
		if started == nil {
			lost = taken
		}
		if (started == nil) == (taken == nil) || !errors.As(lost, new(Refusal)) {
			t.Fatalf("the start says %v, and the taking back %v", started, taken)
		}
		if h := w.history(id); strings.Contains(h, OpStarted) != (started == nil) || strings.Contains(h, OpTakenBack) != (taken == nil) || (w.item(id).Call != nil) != (taken == nil) {
			t.Fatalf("the start says %v, the taking back %v, and the ledger\n%s", started, taken, h)
		}
	}
}

func TestWhoMayAnswerAnActionMayTakeTheAnswerBack(t *testing.T) {
	t.Parallel()
	w, id := atCode(t)
	w.asks(id, toDecide())
	answer := w.given(id, "1")
	stranger := Actor{Name: "eve", Kind: ledger.KindPerson, Roles: []string{Orchestrator}}
	named := Actor{Name: owner.Name, Kind: ledger.KindAgent, Roles: []string{Orchestrator}}
	for _, by := range []Actor{stranger, named, orchestrator, satelle} {
		_, err := w.book.TakeBack(answer, "", by)
		w.refused(err, "an answer is taken back by the operator")
	}
	for _, by := range []Actor{owner, bystander} {
		_, err := w.book.TakeBack(answer, "", by)
		w.must(err)
		answer = w.given(id, "1")
	}
}

func TestAnActionThatOpensAgainClosesNoOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allowing(startingAt(t, "code"), 1))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
		w.asks(id, toDo())
	}
	answer := w.given("sto_1", "done")
	w.opened("sto_2")
	w.back(answer)
	w.opened("sto_1", "sto_2")
	w.replies("sto_2", "done", "")
	w.opened("sto_1")
	w.replies("sto_1", "done", "")
	w.opened("sto_3")
}

func TestTheOrchestratorTakesBackOnlyAnAnswerThatItMayGive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	agent := Actor{Name: "agent", Kind: ledger.KindAgent}
	taken := func(answer uint64, by Actor) error {
		_, err := w.book.TakeBack(answer, "", by)
		return err
	}
	last := func(id string) uint64 {
		given := w.item(id).Given
		return given[len(given)-1].Event
	}

	w.create("sto_1", Created{})
	action, err := w.book.Ask("sto_1", *toDecide(), keeper)
	w.must(err)
	w.unmarked("sto_1")
	for _, by := range []Actor{orchestrator, owner} {
		w.must(w.book.Reply(action, "1", "I know", by))
		w.refused(taken(last("sto_1"), agent), "an answer is taken back by the operator")
		w.must(taken(last("sto_1"), orchestrator))
		if again := w.unmarked("sto_1"); again != action {
			t.Errorf("action %d is open and not %d", again, action)
		}
	}
	w.must(w.book.Reply(action, "2", "it is slow", orchestrator))
	w.refused(w.book.Reply(action, "1", "", owner), orchestrator.Name+" answered it first, with 2: the blue one")
	w.must(taken(last("sto_1"), owner))
	w.must(w.book.Release(action, "the account", orchestrator))
	marked := w.given("sto_1", "1")
	w.refused(taken(marked, orchestrator), "is only for the operator")
	w.must(taken(marked, owner))
	if open := w.called("sto_1"); open.For != ForPerson || open.Mark != "the account" {
		t.Errorf("the action that is open again is %+v", open)
	}
	w.refused(w.book.Reply(action, "1", "I know", orchestrator), "is only for the operator")

	w.create("sto_2", Created{})
	own, err := w.book.Ask("sto_2", *toDo(), orchestrator)
	w.must(err)
	w.must(w.book.Reply(own, "done", "", owner))
	w.refused(taken(last("sto_2"), orchestrator), "only a person takes back an answer to it")
	w.must(taken(last("sto_2"), owner))
	w.must(w.book.Move("sto_2", "blocked", "", "not now", owner))
	err = w.book.Reply(own, "done", "", owner)
	w.refused(err, "there is no open action")
	if strings.Contains(err.Error(), "answered it first") {
		t.Errorf("an answer that was taken back counts as the first: %v", err)
	}
}
