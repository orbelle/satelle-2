package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func toDo() *Call {
	return &Call{Kind: "do", Title: "Approve it", Reason: "only a person may", Steps: []string{"Open the link"}}
}

func toDecide() *Call {
	return &Call{Kind: "decide", Title: "Which one", Reason: "it costs money", Options: []Option{
		{Title: "the red one", Follows: "it is dear"}, {Title: "the blue one", Follows: "it is slow", Recommended: true}}}
}

const redOne = "[[options]]\ntitle = \"red\"\nfollows = \"dear\"\n"

func manned(set *Set) *Set {
	set.People = map[string][]string{owner.Name: owner.Roles}
	return set
}

func (w *world) asksIn(script, text string) {
	w.t.Helper()
	w.must(os.WriteFile(filepath.Join(w.dir, "state", "action-"+script), []byte(text), 0o644))
}

func (w *world) called(id string) *OpenCall {
	w.t.Helper()
	open := w.item(id).Call
	if open == nil {
		w.t.Fatalf("%s has no open action\n%s", id, w.history(id))
	}
	return open
}

func TestAnActionThatDoesNotFitSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	const do, decide = "kind = \"do\"\ntitle = \"t\"\nreason = \"r\"\n", "kind = \"decide\"\ntitle = \"t\"\nreason = \"r\"\n"
	const best = "recommended = true\n"
	const only = "only = \"the account at the bank\"\n"
	for text, want := range map[string]string{
		do + "steps = [\"a\"]\n":                                    "",
		do + only + "steps = [\"a\"]\n":                             "",
		decide + only + redOne + best + redOne:                      "",
		do + "only = \"\"\nsteps = [\"a\"]\n":                       "what only the operator has for it is empty: say it, or leave out only",
		decide + "only = \" \"\n" + redOne + best + redOne:          "what only the operator has for it is empty: say it, or leave out only",
		do + "only = \"the account\\nand more\"\nsteps = [\"a\"]\n": "what only the operator has for it is one line",
		do + "steps = [\"a\", \"b\"]\nlinks = [\"https://example.com\"]\ncommand = \"\"\"\nmake\nmake install\"\"\"\nvalue = \"the account\"\n": "",
		decide + redOne + best + redOne:                            "",
		decide + redOne + redOne + redOne + redOne + redOne + best: "",
		"title = \"t\"\nreason = \"r\"\n":                          `its kind is "", and not do or decide`,
		"kind = \"beg\"\ntitle = \"t\"\nreason = \"r\"\n":          `its kind is "beg", and not do or decide`,
		"kind = \"do\"\nreason = \"r\"\nsteps = [\"a\"]\n":         "it has no title",
		"kind = \"do\"\ntitle = \"t\"\nsteps = [\"a\"]\n":          "it has no reason",
		do:                                "a do has steps",
		do + "steps = [\" \"]\n":          "a do has steps, and none of them is empty",
		do + "steps = [\"a\"]\n" + redOne: "a do has no options",
		decide + "steps = [\"a\"]\n" + redOne + best + redOne: "a decide has no steps, links, command or value",
		decide + "links = [\"a\"]\n" + redOne + best + redOne: "a decide has no steps, links, command or value",
		decide + "command = \"a\"\n" + redOne + best + redOne: "a decide has no steps, links, command or value",
		decide + "value = \"a\"\n" + redOne + best + redOne:   "a decide has no steps, links, command or value",
		decide:                                 "a decide has two options or more, and this has none",
		decide + redOne + best:                 "with one option this is no decision, and the work goes on with that option: red",
		decide + redOne:                        "with one option this is no decision, and the work goes on with that option: red",
		decide + redOne + redOne:               "exactly one option is recommended, and here 0 are",
		decide + redOne + best + redOne + best: "exactly one option is recommended, and here 2 are",
		decide + redOne + best + "[[options]]\ntitle = \"blue\"\n":   "option 2 does not have both a title and what follows from it",
		decide + redOne + best + "[[options]]\nfollows = \"slow\"\n": "option 2 does not have both a title and what follows from it",
		do + "steps = [\"a\"]\nby = \"ann\"\n":                       "unknown key by",
		do + "steps = [\"a\"]\nurgent = true\n":                      "unknown key urgent",
		do + "steps = \"a\"\n":                                       "the action cannot be read",
	} {
		call, err := ReadCall([]byte(text))
		if err == nil {
			err = call.fault()
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%v, want %q for\n%s", err, want, text)
		}
	}
	for text, fits := range map[string]bool{`{"kind":"do","title":"t","reason":"r","steps":["a"]}`: true, `{"kind":"do","by":"ann"}`: false, `{"kind":"do","urgent":true}`: false, `"do"`: false} {
		if _, err := CallOf([]byte(text)); (err == nil) != fits {
			t.Errorf("%s: %v", text, err)
		}
	}
	call, err := CallOf([]byte(`{"kind":"do","title":"t","reason":"r","steps":["a"],"only":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := call.fault(); err == nil || !strings.Contains(err.Error(), "what only the operator has for it is empty") {
		t.Errorf("an empty line in JSON: %v", err)
	}
}

func TestAStepWhoseActionDoesNotFitFailsWithTheReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "pr"))
	w.asksIn("pr", "kind = \"decide\"\ntitle = \"t\"\nreason = \"r\"\n"+redOne)
	w.create("sto_1", Created{})
	one := *toDecide()
	one.Options = one.Options[:1]
	w.reports["coder"] = []Report{{Call: &one}, {Verdict: Cannot, Reason: "enough"}}
	w.until("sto_1", "blocked")
	w.went("sto_1", "pr fail code fail code stuck blocked")
	for i, want := range []string{"goes on with that option: red", "goes on with that option: the red one"} {
		if got := w.moves("sto_1")[i].Reason; !strings.HasSuffix(got, want) {
			t.Errorf("move %d says %q, and not %q", i, got, want)
		}
	}
	if strings.Contains(w.history("sto_1"), OpAsked) {
		t.Errorf("the operator is asked\n%s", w.history("sto_1"))
	}
}

func TestAnActionOfAScriptCountsOnlyWhenItExitsWithZero(t *testing.T) {
	t.Parallel()
	const sound = "kind = \"do\"\ntitle = \"Approve it\"\nreason = \"r\"\nsteps = [\"a\"]\n"
	for name, c := range map[string]struct {
		script, text string
		code         int
		asks         bool
		step         string
	}{
		"it exits with 0":         {"pr", sound, 0, true, "pr"},
		"it fails":                {"pr", sound, 1, false, "code"},
		"it cannot":               {"pr", sound, 75, false, "blocked"},
		"it is empty":             {"pr", "\n", 0, false, "approval"},
		"it cannot be read":       {"pr", "kind = ", 0, false, "code"},
		"the script is of a gate": {"test", sound, 0, false, "pr"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := "pr"
			if c.script == "test" {
				start = "unit-tests"
			}
			w := newWorld(t, startingAt(t, start))
			w.asksIn(c.script, c.text)
			w.exits(c.script, c.code)
			w.reports["coder"] = []Report{{Verdict: Cannot, Reason: "enough"}}
			w.create("sto_1", Created{})
			w.settle()
			it := w.item("sto_1")
			if (it.Call != nil) != c.asks || c.asks && (it.Call.Title != "Approve it" || it.Call.By != "pr" || len(w.moves("sto_1")) != 0) {
				t.Fatalf("%+v\n%s", it.Call, w.history("sto_1"))
			}
			if moves := w.moves("sto_1"); !c.asks && moves[0].To != c.step {
				t.Fatalf("it went to %s and not to %s\n%s", moves[0].To, c.step, w.history("sto_1"))
			}
		})
	}
}

func TestAnItemWaitsAtItsStepUntilItsActionIsAnswered(t *testing.T) {
	t.Parallel()
	for answer, call := range map[string]*Call{"done": toDo(), "cannot": toDo(), "back": toDo(), "2": toDecide(), "none": toDecide()} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, manned(startingAt(t, "code", "delivery.toml", "fail = \"code\"\nhold = { rounds = 3, to = \"blocked\" }\n\n[steps.unit-tests]",
				"fail = \"code\"\nlimit = \"1h\"\nhold = { rounds = 3, to = \"blocked\" }\n\n[steps.unit-tests]")))
			w.create("sto_1", Created{})
			w.reports["coder"] = []Report{{Call: call}}
			w.settle()
			open := w.called("sto_1")
			w.waits("sto_1", open.awaits())
			if got, is := w.aside("sto_1"); !is || got.For != ForPerson || got.OnHold || !got.Since.Equal(w.now()) {
				t.Errorf("it is set aside as %+v %v", got, is)
			}
			if it := w.item("sto_1"); it.Place != "" || it.Step != "code" || open.By != "coder" {
				t.Errorf("it has a place at %q, is at %s and was asked for by %s", it.Place, it.Step, open.By)
			}
			w.pass(100 * time.Hour)
			w.settle()
			w.exits("vet", 1)
			w.must(w.book.Reply(open.ID, answer, "a note", owner))
			w.settle()
			var given []string
			for _, a := range w.seen {
				if a.Skill == "coder" {
					given = append(given, a.Step)
				}
			}
			if len(given) != 3 || strings.Contains(w.path("sto_1"), CauseStuck) {
				t.Fatalf("the step ran %d times, and it went %s\n%s", len(given), w.path("sto_1"), w.history("sto_1"))
			}
			if it := w.item("sto_1"); it.Call != nil || it.Replied != nil {
				t.Errorf("after a pass it keeps %+v and %+v", it.Call, it.Replied)
			}
		})
	}
}

func (w *world) replies(id, answer, note string) {
	w.t.Helper()
	w.must(w.book.Reply(w.called(id).ID, answer, note, owner))
}

func (w *world) asks(id string, c *Call) {
	w.t.Helper()
	_, err := w.book.Ask(id, *c, orchestrator)
	w.must(err)
}

func TestAnAnswerIsGivenUntilTheItemPassesTheStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.asks("sto_1", toDecide())
	w.pause("sto_1")
	w.replies("sto_1", "2", "the blue")
	w.unpause("sto_1")
	w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
	w.asks("sto_1", toDo())
	w.settle()
	w.at("sto_1", "blocked")
	w.replies("sto_1", "done", "it is done")
	w.waits("sto_1", "set aside from code: wait")
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	var had []string
	run := w.loop.Runners[KindAgent]
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		if r := w.item("sto_1").Replied; r != nil && r.Step == a.Step {
			had = append(had, r.Says()+" "+r.Note+" "+r.By)
		}
		return run.Run(ctx, a)
	})
	w.exits("vet", 1)
	w.settle()
	if !slices.Equal(had, []string{"done it is done ann", "done it is done ann"}) || w.item("sto_1").Replied != nil {
		t.Fatalf("the step was given %q\n%s", had, w.history("sto_1"))
	}
	if says := (Replied{Call: *toDecide(), Answer: "2"}).Says(); says != "2: the blue one" {
		t.Errorf("a decision says %q", says)
	}
}

func TestAMoveTakesTheActionAwayAndNewWordsLeaveIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	w.create("sto_1", Created{Title: "one"})
	w.asks("sto_1", toDo())
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	id := w.called("sto_1").ID
	w.must(w.book.Move("sto_1", "blocked", "", "not now", owner))
	w.refused(w.book.Reply(id, "done", "", owner), "there is no open action")
	w.must(w.book.Move("sto_1", Prior, "", "now", owner))
	w.asks("sto_1", toDo())
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	if it := w.item("sto_1"); it.Call != nil || it.Request == nil {
		t.Fatalf("a move that is judged leaves %+v", it.Call)
	}
	w.until("sto_1", "cancelled")
}

func TestAnItemThatWaitsForTheOperatorHoldsNobodyUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(loaded(t, lookedAt(t))))
	w.waiting("sto_1")
	w.waiting("sto_2")
	w.asks("sto_1", toDo())
	w.pass(11 * day)
	if w.dueLook("sto_1") != nil || w.dueLook("sto_2") == nil {
		t.Error("the look at the next story waits for one that the operator has")
	}

	y := newYard(t, 1)
	for _, id := range of("first", "one", "two") {
		y.raise(id)
	}
	y.asks("one", toDo())
	if got := y.held("one"); !got.Asks || got.Awaits != y.called("one").awaits() {
		t.Errorf("before the step where stories wait it %+v", got)
	}
	y.only("first")
	y.at("two", "yard")
	y.at("one", "door")

	y = newYard(t, 1000, "[depends]", "[[workflows.rule]]\ntag = \"now\"\nworkflow = \"line\"\nurgent = true\n\n[depends]", "default =", "urgent = 1\ndefault =")
	y.letIn("one", "now")
	y.letIn("two", "now")
	y.asks("one", toDo())
	if applied, state := y.fold(); !applied.Urgent(state, y.now(), "two") || applied.Urgent(state, y.now(), "one") {
		t.Error("the urgent place is kept by a story that the operator has")
	}
}

func TestWhoMayAskAndReplyAndWhatIsRefused(t *testing.T) {
	t.Parallel()
	account := "the account at the bank"
	for name, only := range map[string]*string{"an action": nil, "one that only the operator can deal with": &account} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			whoMayAskAndReply(t, only)
		})
	}
}

func whoMayAskAndReply(t *testing.T, only *string) {
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	ask := func(id string, c *Call, by Actor) error { _, err := w.book.Ask(id, *c, by); return err }
	w.refused(ask("sto_1", toDo(), Actor{Name: "agent", Kind: ledger.KindAgent}), "agent is neither")
	w.refused(ask("sto_9", toDo(), keeper), "there is no item sto_9")
	w.refused(ask("sto_1", &Call{Kind: "do", Title: "t", Reason: "r"}, keeper), "a do has steps")
	value, choice := toDo(), toDecide()
	value.Value, value.Only, choice.Only = "the account", only, only
	id, err := w.book.Ask("sto_1", *value, orchestrator)
	w.must(err)
	if open := w.called("sto_1"); open.ID != id || open.By != orchestrator.Name {
		t.Errorf("%d is open as %+v", id, open)
	}
	w.refused(ask("sto_1", toDo(), keeper), "sto_1 has an open action already")
	stranger := Actor{Name: "eve", Kind: ledger.KindPerson, Roles: []string{Orchestrator}}
	named := Actor{Name: owner.Name, Kind: ledger.KindAgent, Roles: []string{Orchestrator}}
	for _, by := range []Actor{stranger, named, orchestrator, satelle} {
		w.refused(w.book.Reply(id, "done", "it", by), "is answered by the operator")
	}
	w.refused(w.book.Reply(id+1, "done", "it", owner), "there is no open action")
	for _, answer := range []string{"1", "none", "yes", ""} {
		w.refused(w.book.Reply(id, answer, "it", owner), "the answers are done, cannot, back")
	}
	w.refused(w.book.Reply(id, "done", " ", owner), "asks for a value, the account")
	w.refused(w.book.Reply(id, "back", "", owner), "with a note")
	w.must(w.book.Reply(id, "done", "7731", owner))
	w.refused(w.book.Reply(id, "done", "7731", owner), "there is no open action")
	w.asks("sto_2", choice)
	for _, answer := range []string{"done", "0", "3", "cannot"} {
		w.refused(w.book.Reply(w.called("sto_2").ID, answer, "it", owner), "the answers are 1, 2, none, back")
	}
	w.replies("sto_2", "none", "")
	w.must(w.book.Move("sto_2", "cancelled", "", "not needed", owner))
	w.until("sto_2", "cancelled")
	w.refused(ask("sto_2", toDo(), keeper), "sto_2 ended at cancelled")
}

func allowing(set *Set, most int) *Set {
	if set.Actions == nil {
		set.Actions = &Actions{}
	}
	set.Actions.AtOnce = &most
	return manned(set)
}

func (w *world) opened(ids ...string) {
	w.t.Helper()
	var open []string
	_, state := w.fold()
	for _, id := range state.Order {
		it := state.Items[id]
		switch {
		case it.Call == nil:
		case it.Call.For == ForPerson:
			open = append(open, id)
			w.isFor(id, ForPerson)
		default:
			w.isFor(id, ForOrchestrator)
			if !strings.Contains(it.Call.awaits(), NoRoom) || it.Place != "" {
				w.t.Errorf("%s %s, and has a place at %q", id, it.Call.awaits(), it.Place)
			}
		}
	}
	if !slices.Equal(open, ids) {
		w.t.Fatalf("open to the operator are %q, want %q", open, ids)
	}
}

func TestAnActionOverTheLimitWaitsItsTurnAndOpensWhenAnotherEnds(t *testing.T) {
	t.Parallel()
	crowded := func(t *testing.T, calls ...*Call) *world {
		w := newWorld(t, allowing(startingAt(t, "code"), 1))
		for i, c := range calls {
			id := "sto_" + string(rune('1'+i))
			w.create(id, Created{})
			w.asks(id, c)
		}
		w.opened("sto_1")
		return w
	}
	for name, end := range map[string]func(*world){
		"an answer":             func(w *world) { w.replies("sto_1", "done", "") },
		"a question":            func(w *world) { w.replies("sto_1", "back", "what for?") },
		"a move":                func(w *world) { w.must(w.book.Move("sto_1", "blocked", "", "not now", owner)) },
		"a move that is judged": func(w *world) { w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := crowded(t, toDo(), toDecide(), toDo())
			end(w)
			w.opened("sto_2")
			w.replies("sto_2", "1", "")
			w.opened("sto_3")
		})
	}

	w := crowded(t, toDo(), toDo(), toDo(), toDecide(), toDo())
	waiting := w.called("sto_2").ID
	w.refused(w.book.Reply(waiting, "done", "", owner), NoRoom)
	w.refused(w.book.Release(waiting, "it is urgent", orchestrator), NoRoom)
	w.must(w.book.Withdraw(waiting, "do it yourself", orchestrator))
	if r := w.item("sto_2").Refused; r == nil || r.Note != "do it yourself" {
		t.Errorf("the step is told %+v", r)
	}
	w.must(w.book.Move("sto_3", "blocked", "", "not now", owner))
	w.opened("sto_1")
	w.replies("sto_1", "done", "")
	w.opened("sto_4")
	w.replies("sto_4", "2", "")
	w.opened("sto_5")

	set := allowing(judging(startingAt(t, "code"), 1), 1)
	set.Actions.Decide = nil
	w = newWorld(t, set)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		w.create(id, Created{})
	}
	w.asks("sto_4", toDo())
	w.asks("sto_1", toDecide())
	w.asks("sto_2", toDo())
	w.asks("sto_3", toDecide())
	w.judges("judge-do", Failed, Failed)
	w.settle()
	w.must(w.book.Release(w.called("sto_4").ID, "it is right", orchestrator))
	w.must(w.book.Withdraw(w.called("sto_2").ID, "say why", orchestrator))
	w.asks("sto_2", toDo())
	w.settle()
	w.opened("sto_1")
	w.replies("sto_1", "1", "")
	w.opened("sto_3")
	w.replies("sto_3", "1", "")
	w.opened("sto_4")
	w.replies("sto_4", "done", "")
	w.opened("sto_2")
}

func TestAnotherLimitClosesNoOpenActionAndOpensWhatHasRoom(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allowing(startingAt(t, "code"), 2))
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5"} {
		w.create(id, Created{})
		w.asks(id, toDo())
	}
	w.opened("sto_1", "sto_2")
	_, err := w.book.Apply(allowing(startingAt(t, "code"), 1), owner)
	w.must(err)
	w.opened("sto_1", "sto_2")
	w.replies("sto_2", "done", "")
	w.opened("sto_1")
	w.replies("sto_1", "done", "")
	w.opened("sto_3")
	_, err = w.book.Apply(manned(startingAt(t, "code")), owner)
	w.must(err)
	w.opened("sto_3", "sto_4", "sto_5")
}
