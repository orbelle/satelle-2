package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

func toAllow() *Call {
	return &Call{Kind: "allow", Title: "Delete the old pictures", Reason: "nobody can bring them back", Act: "Delete every picture", Target: "the bucket", Command: "rm --all Bucket", Refused: "the bucket stays"}
}

const redOne = "[[options]]\ntitle = \"red\"\nfollows = \"dear\"\n"

func manned(set *Set) *Set {
	set.People = map[string][]string{owner.Name: owner.Roles, bystander.Name: nil}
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
	parts := []string{"kind = \"allow\"\n", "title = \"t\"\n", "reason = \"r\"\n", "act = \"a\"\n", "target = \"b\"\n", "refused = \"c\"\n"}
	allow := strings.Join(parts, "")
	without := func(i int) string { return strings.Join(slices.Delete(slices.Clone(parts), i, i+1), "") }
	move := func(answer, to string) string { return "[[moves]]\nanswer = \"" + answer + "\"\nto = \"" + to + "\"\n" }
	for text, want := range map[string]string{
		allow:                                  "",
		allow + "command = \"make\"\n":         "",
		without(1):                             "it has no title",
		without(2):                             "it has no reason",
		without(3):                             "an allow names in act exactly what is allowed",
		without(4):                             "an allow names in target what the act is applied to",
		without(5):                             "an allow says in refused what happens without it",
		without(3) + "act = \" \"\n":           "an allow names in act exactly what is allowed",
		allow + "steps = [\"a\"]\n":            "an allow has no steps, links, value, options or only",
		allow + "links = [\"a\"]\n":            "an allow has no steps, links, value, options or only",
		allow + "value = \"a\"\n":              "an allow has no steps, links, value, options or only",
		allow + "only = \"a\"\n":               "an allow has no steps, links, value, options or only",
		allow + redOne:                         "an allow has no steps, links, value, options or only",
		do + "steps = [\"a\"]\n" + parts[3]:    "a do has no act, target or refused",
		decide + parts[4] + redOne:             "a decide has no act, target or refused",
		do + "steps = [\"a\"]\n" + parts[5]:    "a do has no act, target or refused",
		do + "steps = [\"a\"]\n":               "",
		do + only + "steps = [\"a\"]\n":        "",
		decide + only + redOne + best + redOne: "",
		do + "only = \" \"\nsteps = [\"a\"]\n": "",
		do + "only = \"the account\\nand more\"\nsteps = [\"a\"]\n":                                                                             "what only the operator has for it is one line",
		do + "steps = [\"a\", \"b\"]\nlinks = [\"https://example.com\"]\ncommand = \"\"\"\nmake\nmake install\"\"\"\nvalue = \"the account\"\n": "",
		decide + redOne + best + redOne:                            "",
		decide + redOne + redOne + redOne + redOne + redOne + best: "",
		"title = \"t\"\nreason = \"r\"\n":                          `its kind is "", and not do, decide or allow`,
		"kind = \"beg\"\ntitle = \"t\"\nreason = \"r\"\n":          `its kind is "beg", and not do, decide or allow`,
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
		decide + redOne + best + "[[options]]\ntitle = \"blue\"\n":           "option 2 does not have both a title and what follows from it",
		decide + redOne + best + "[[options]]\nfollows = \"slow\"\n":         "option 2 does not have both a title and what follows from it",
		do + "steps = [\"a\"]\nby = \"ann\"\n":                               "unknown key by",
		do + "steps = [\"a\"]\nurgent = true\n":                              "unknown key urgent",
		do + "steps = \"a\"\n":                                               "the action cannot be read",
		do + "steps = [\"a\"]\n" + move("done", "x") + move("cannot", "y"):   "",
		decide + redOne + best + redOne + move("2", "x") + move("none", "y"): "",
		allow + move("no", "x"):                                              "",
		do + "steps = [\"a\"]\n" + move("1", "x"):                            "a move is for the answer \"1\", and the answers are done, cannot, back",
		decide + redOne + best + redOne + move("3", "x"):                     "a move is for the answer \"3\", and the answers are 1, 2, none, back",
		do + "steps = [\"a\"]\n" + move("done", " "):                         "the move of the answer done names no step in to",
		do + "steps = [\"a\"]\n" + move("done", "x") + move("done", "y"):     "the answer done has two moves",
		do + "steps = [\"a\"]\n" + move("back", "x"):                         "the answer back asks a question, and moves nothing",
		allow + move("once", "x"):                                            "the answer once permits an act in one run of the step",
		allow + move("always", "x"):                                          "the answer always permits an act in one run of the step",
		do + "steps = [\"a\"]\n[[moves]]\nanswer = \"done\"\nat = \"x\"\n":   "unknown key moves.at",
	} {
		call, err := ReadCall([]byte(text))
		if err == nil {
			err = call.fault()
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%v, want %q for\n%s", err, want, text)
		}
	}
	for text, fits := range map[string]bool{`{"kind":"do","title":"t","reason":"r","steps":["a"]}`: true, `{"kind":"do","by":"ann"}`: false, `{"kind":"do","urgent":true}`: false, `{"kind":"do","work":true}`: false, `"do"`: false} {
		if _, err := CallOf([]byte(text)); (err == nil) != fits {
			t.Errorf("%s: %v", text, err)
		}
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
			w.waits("sto_1", open.Awaits())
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
	if got := y.held("one"); !got.Asks || got.Awaits != y.called("one").Awaits() {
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
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	ask := func(id string, c *Call, by Actor) error { _, err := w.book.Ask(id, *c, by); return err }
	w.refused(ask("sto_1", toDo(), Actor{Name: "agent", Kind: ledger.KindAgent}), "agent is neither")
	w.refused(ask("sto_9", toDo(), keeper), "there is no item sto_9")
	w.refused(ask("sto_1", &Call{Kind: "do", Title: "t", Reason: "r"}, keeper), "a do has steps")
	value := toDo()
	value.Value = "the account"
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
	w.refused(w.book.Reply(id, "back", "", owner), "with a note")
	w.must(w.book.Reply(id, "done", "", owner))
	w.refused(w.book.Reply(id, "done", "7731", owner), "there is no open action")
	w.asks("sto_2", toDecide())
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
			if !strings.Contains(it.Call.Awaits(), NoRoom) || it.Place != "" {
				w.t.Errorf("%s %s, and has a place at %q", id, it.Call.Awaits(), it.Place)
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

	set, one := allowing(startingAt(t, "code"), 2), 1
	set.Actions.AllowAtOnce = &one
	w = newWorld(t, set)
	for i, c := range []*Call{toAllow(), toAllow(), toDo(), toDo(), toAllow()} {
		id := "sto_" + strconv.Itoa(i+1)
		w.create(id, Created{})
		w.asks(id, c)
	}
	w.opened("sto_1", "sto_3")
	w.replies("sto_3", "done", "")
	w.opened("sto_1", "sto_4")
	w.replies("sto_1", "no", "")
	w.opened("sto_2", "sto_4")
	w.replies("sto_2", "once", "")
	w.opened("sto_4", "sto_5")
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

func firstly(set *Set) *Set {
	if set.Actions == nil {
		set.Actions = &Actions{}
	}
	set.Actions.First = ForOrchestrator
	return manned(set)
}

func (w *world) unmarked(id string) uint64 {
	w.t.Helper()
	open := w.called(id)
	if !open.Unmarked() || open.Awaits() != "waits for the orchestrator, action "+strconv.FormatUint(open.ID, 10)+": "+open.Title {
		w.t.Fatalf("%s %s, with the mark %q\n%s", id, open.Awaits(), open.Mark, w.history(id))
	}
	w.isFor(id, ForPerson)
	return open.ID
}

func TestTheOrchestratorAnswersAnActionOrPassesItOnForGood(t *testing.T) {
	t.Parallel()
	const account = "the account at the bank"
	for answer, call := range map[string]*Call{"done": toDo(), "cannot": toDo(), "back": toDo(), "2": toDecide(), "none": toDecide()} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, firstly(startingAt(t, "code")))
			w.create("sto_1", Created{})
			call.Only = " " + account
			w.reports["coder"] = []Report{{Call: call}}
			w.settle()
			id := w.unmarked("sto_1")
			if open := w.called("sto_1"); open.Only != account {
				t.Errorf("the proposal is kept as %q", open.Only)
			}
			w.refused(w.book.Reply(id, answer, " ", orchestrator), "with")
			w.refused(w.book.Reply(id, "maybe", "I know", orchestrator), "the answers are")
			w.must(w.book.Reply(id, answer, "I know", orchestrator))
			if r := w.item("sto_1").Replied; r == nil || r.Answer != answer || r.Note != "I know" || r.By != orchestrator.Name || !r.Orchestrator {
				t.Errorf("the step is given %+v", r)
			}
			w.until("sto_1", "done")
		})
	}

	w := newWorld(t, allowing(firstly(startingAt(t, "code")), 1))
	agent := Actor{Name: "agent", Kind: ledger.KindAgent}
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, Created{})
		w.reports["coder"] = []Report{{Call: toDo()}}
		w.settle()
		action := w.unmarked(id)
		w.refused(w.book.Reply(action, "done", "I know", agent), "is answered by the operator")
		w.refused(w.book.Release(action, account, agent), "agent is neither")
		w.refused(w.book.Release(action, " ", orchestrator), "say in one line what only the operator has for it")
		w.refused(w.book.Release(action, "the account\nand more", orchestrator), "is one line")
		w.refused(w.book.Withdraw(action, "do it yourself", orchestrator), "it is answered or passed on")
		w.unmarked(id)
	}
	first, second := w.called("sto_1").ID, w.called("sto_2").ID
	w.must(w.book.Release(first, account, orchestrator))
	w.must(w.book.Release(second, "the key", keeper))
	w.pause("sto_1")
	for range 2 {
		for action, has := range map[uint64]string{first: account, second: "the key"} {
			want := "is only for the operator: only a person of this factory answers it, who has " + has
			w.refused(w.book.Reply(action, "done", "I know", orchestrator), want)
			w.refused(w.book.Withdraw(action, "do it yourself", orchestrator), want)
			w.refused(w.book.Reply(action, "done", "I know", agent), "is answered by the operator")
			if err := w.book.Release(action, "nothing", orchestrator); err == nil {
				t.Errorf("action %d is marked again", action)
			}
		}
		w.must(w.book.Restart())
	}
	w.refused(w.book.Reply(second, "done", "", owner), NoRoom)
	w.must(w.book.Reply(first, "done", "", owner))
	if open := w.called("sto_2"); open.For != ForPerson || open.Mark != "the key" {
		t.Errorf("the one that waited for room is %+v", open)
	}
	w.must(w.book.Reply(second, "done", "", owner))
	if r := w.item("sto_2").Replied; r == nil || r.Orchestrator {
		t.Errorf("an answer of the owner is %+v", r)
	}
}

func TestTheFirstAnswerHoldsAndTheOtherIsToldWhoWasFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	for id, by := range map[string][2]Actor{"sto_1": {owner, orchestrator}, "sto_2": {orchestrator, owner}} {
		w.create(id, Created{})
		w.reports["coder"] = []Report{{Call: toDecide()}}
		w.settle()
		action := w.unmarked(id)
		w.must(w.book.Reply(action, "2", "it is slow", by[0]))
		said := by[0].Name + " answered it first, with 2: the blue one"
		w.refused(w.book.Reply(action, "1", "it is dear", by[1]), said)
		w.until(id, "done")
		w.refused(w.book.Reply(action, "1", "it is dear", by[1]), said)
		w.refused(w.book.Release(action, "the account", orchestrator), said)
		if n := strings.Count(w.history(id), OpReplied); n != 1 {
			t.Errorf("%d answers of %s are in the ledger", n, id)
		}
	}
}

func TestTheOrchestratorCanOnlyPassOnWhatItAskedForItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t, firstly(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.reports["coder"] = []Report{{Call: toDo()}}
	w.settle()
	namesake := Actor{Name: w.called("sto_1").By, Kind: ledger.KindAgent, Roles: []string{Orchestrator}}
	w.must(w.book.Reply(w.unmarked("sto_1"), "done", "I know", namesake))

	other := Actor{Name: "another program", Kind: ledger.KindAgent, Roles: []string{Orchestrator}}
	for id, by := range map[string]Actor{"sto_2": orchestrator, "sto_3": keeper} {
		w.create(id, Created{})
		_, err := w.book.Ask(id, *toDo(), by)
		w.must(err)
	}
	own := w.unmarked("sto_2")
	for _, by := range []Actor{orchestrator, other} {
		w.refused(w.book.Reply(own, "done", "I know", by), "can only pass it on")
	}
	w.must(w.book.Release(own, "the account", orchestrator))
	w.must(w.book.Reply(own, "done", "", owner))
	w.must(w.book.Reply(w.unmarked("sto_3"), "done", "I know", orchestrator))
}

func TestOnlyAPersonGivesAPermission(t *testing.T) {
	t.Parallel()
	agent := Actor{Name: "agent", Kind: ledger.KindAgent}
	for name, c := range map[string]struct{ first, added bool }{"a step": {false, false}, "a step, with the orchestrator first": {true, false}, "satelle ask": {false, true}, "satelle ask, with the orchestrator first": {true, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			set := manned(startingAt(t, "code"))
			if c.first {
				set = firstly(set)
			}
			w := newWorld(t, set)
			w.create("sto_1", Created{})
			if c.added {
				w.asks("sto_1", toAllow())
			} else {
				w.reports["coder"] = []Report{{Call: toAllow()}}
				w.settle()
			}
			if c.first && !c.added {
				w.isFor("sto_1", ForOrchestrator)
				w.must(w.book.Release(w.called("sto_1").ID, "it cannot go on without", orchestrator))
			}
			w.isFor("sto_1", ForPerson)
			id := w.called("sto_1").ID
			for _, answer := range []string{"once", "always", "no", "back"} {
				for _, by := range []Actor{orchestrator, agent, Client("Claude for ann", owner.Name)} {
					if err := w.book.Reply(id, answer, "I say so", by); err == nil {
						t.Errorf("%s answers %s", by.Name, answer)
					}
				}
				w.must(w.book.Reply(id, answer, "I say so", owner))
				given := w.item("sto_1").Given
				event := given[len(given)-1].Event
				for _, by := range []Actor{orchestrator, agent} {
					if _, err := w.book.TakeBack(event, "", by); err == nil {
						t.Errorf("%s takes %s back", by.Name, answer)
					}
				}
				w.back(event)
			}
			w.refused(w.book.Reply(id, "back", " ", owner), "with a note")
			w.refused(w.book.Reply(id, "done", "", owner), "the answers are once, always, no, back")
		})
	}
}

func TestTheOrchestratorEndsARequestForPermissionOnlyBeforeTheOperatorHasIt(t *testing.T) {
	t.Parallel()
	asked := func(t *testing.T, set *Set, before ...string) *world {
		w := newWorld(t, set)
		for _, id := range before {
			w.create(id, Created{})
			w.asks(id, toDo())
		}
		w.create("sto_1", Created{})
		a := w.starting("sto_1", "")
		w.must(w.book.Do(a, satelle, w.loop.Worker))
		result := a.Answer("", "")
		result.Report = Report{Call: toAllow()}
		w.must(w.book.Finish(result, satelle))
		return w
	}
	reviewed := func(t *testing.T) *Set {
		set := judging(startingAt(t, "code"), 1)
		set.Actions.Allow = &ActionReview{Agent: "checker", Skill: "judge-allow", Refusals: 1}
		return set
	}
	for name, c := range map[string]struct {
		w   *world
		who string
	}{
		"while it is reviewed":                {asked(t, reviewed(t)), ForReview},
		"while it waits for the orchestrator": {asked(t, firstly(startingAt(t, "code"))), ForOrchestrator},
		"while it waits for room":             {asked(t, allowing(startingAt(t, "code"), 1), "sto_0"), ForOrchestrator},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.w
			w.isFor("sto_1", c.who)
			id := w.called("sto_1").ID
			w.refused(w.book.Withdraw(id, " ", orchestrator), "with a reason")
			w.refused(w.book.Withdraw(id, "use the copy", Actor{Name: "agent", Kind: ledger.KindAgent}), "agent is neither")
			w.must(w.book.Withdraw(id, "use the copy", orchestrator))
			if r := w.item("sto_1").Refused; r == nil || r.Note != "use the copy" || r.Call.Act != toAllow().Act {
				t.Errorf("the step is told %+v", r)
			}
			w.starting("sto_1", "")
		})
	}

	w := asked(t, firstly(startingAt(t, "code")))
	id := w.called("sto_1").ID
	w.refused(w.book.Release(id, "", orchestrator), "with a reason")
	w.must(w.book.Release(id, "it is needed", orchestrator))
	w.isFor("sto_1", ForPerson)
	w.refused(w.book.Withdraw(id, "use the copy", orchestrator), "is only for the operator")
}

func (w *world) runs(id string) (Action, string) {
	w.t.Helper()
	if w.item(id).Revision.ID == "" {
		w.read(id)
	}
	a := w.starting(id, "")
	w.must(w.book.Do(a, satelle, w.loop.Worker))
	it := w.item(id)
	return a, it.Replied.Permission(id)
}

func TestAPermissionIsGivenToOneRunOfItsStepAndNoOther(t *testing.T) {
	t.Parallel()
	allowed := func(t *testing.T, step, answer string) *world {
		w := newWorld(t, manned(startingAt(t, step)))
		w.create("sto_1", Created{})
		w.asks("sto_1", toAllow())
		w.replies("sto_1", answer, "")
		return w
	}
	texts := map[string]string{}
	for _, answer := range []string{"once", "always"} {
		w := allowed(t, "code", answer)
		at := w.now()
		w.pass(time.Minute)
		id := w.item("sto_1").Replied.ID
		_, texts[answer] = w.runs("sto_1")
		want := "action " + strconv.FormatUint(id, 10) + "\nallowed: Delete every picture\nto what: the bucket\ncommand: rm --all Bucket\nallowed by: ann, " + at.Format(time.RFC3339) +
			"\nit covers this act on sto_1 for this one run of step code, and nothing else"
		if texts[answer] != want {
			t.Errorf("after %s the run is told\n%s\nand not\n%s", answer, texts[answer], want)
		}
		w.must(w.book.Restart())
		if _, state := w.fold(); state.Items["sto_1"].Replied.Permission("sto_1") != want {
			t.Errorf("read anew, the ledger gives %+v", state.Items["sto_1"].Replied)
		}
	}
	if texts["once"] != texts["always"] {
		t.Errorf("once gives\n%s\nand always\n%s", texts["once"], texts["always"])
	}

	w := allowed(t, "code", "always")
	w.reports["coder"] = []Report{{Verdict: Passed}}
	var had []bool
	run := w.loop.Runners[KindAgent]
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		it := w.item("sto_1")
		had = append(had, it.Replied.Permission(a.Item) != "")
		return run.Run(ctx, a)
	})
	w.exits("vet", 1)
	w.until("sto_1", "done")
	if len(had) < 2 || !had[0] || slices.Contains(had[1:], true) {
		t.Errorf("after a gate failed the runs had it: %v", had)
	}

	w = allowed(t, "code", "once")
	w.runs("sto_1")
	w.asks("sto_1", toAllow())
	if w.isFor("sto_1", ForPerson); w.called("sto_1").Title != toAllow().Title {
		t.Error("the same act cannot be asked for again after it was allowed")
	}

	for name, again := range map[string]func(*world, Action){
		"the host went away": func(w *world, _ Action) { w.must(w.book.Lapse("sto_1", w.loop.Worker, "gone", satelle)) },
		"the agent was at its limit": func(w *world, a Action) {
			r := a.Answer("", "")
			r.Report = Report{Verdict: Cannot, Reason: "at its limit", Limit: &Limit{Account: Account{Program: "one"}, Until: w.now()}}
			w.must(w.book.limited(r, satelle))
		},
	} {
		w = allowed(t, "code", "once")
		a, first := w.runs("sto_1")
		again(w, a)
		if _, second := w.runs("sto_1"); first == "" || second != "" {
			t.Errorf("when %s, the runs had %q and %q", name, first, second)
		}
	}

	const twoSteps = "start = \"first\"\n[steps.first]\ncommand = \"vet\"\npass = \"second\"\n[steps.second]\ncommand = \"vet\"\npass = \"done\"\n"
	small := func(t *testing.T) *world {
		w := newWorld(t, manned(smallFlow(t, "aaa", twoSteps)))
		w.create("sto_1", Created{})
		return w
	}
	for name, c := range map[string]struct {
		open func(*testing.T) *world
		then func(*world)
		has  bool
	}{
		"an adoption at the same step": {small, func(w *world) {
			w.applies(manned(smallFlow(w.t, "bbb", twoSteps)))
			w.does(KindAdopt, "sto_1")
		}, true},
		"an adoption at another step": {small, func(w *world) {
			w.applies(manned(smallFlow(w.t, "bbb", "start = \"second\"\n[steps.second]\ncommand = \"vet\"\npass = \"done\"\n")))
			w.must(w.book.Adopt("sto_1", "second", "it is better", owner))
		}, false},
		"another workflow": {func(t *testing.T) *world {
			w := newWorld(t, manned(loaded(t, inboxLook(t))))
			w.waiting("sto_1")
			return w
		}, func(w *world) {
			w.must(w.book.Reword("sto_1", Created{Title: "another", Category: "small", Repository: "child"}, owner))
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.open(t)
			w.asks("sto_1", toAllow())
			w.replies("sto_1", "once", "")
			c.then(w)
			if r := w.item("sto_1").Replied; (r.Permission("sto_1") != "") != c.has {
				t.Errorf("the item has %+v", r)
			}
		})
	}

	for name, leaves := range map[string]struct {
		step string
		do   func(*world)
	}{
		"a move there and back": {"code", func(w *world) {
			w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
			w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
		}},
		"a step without work": {"blocked", func(w *world) { w.must(w.book.Move("sto_1", Prior, "", "go on", owner)) }},
		"the answer taken back": {"code", func(w *world) {
			w.back(w.item("sto_1").Given[0].Event)
			w.replies("sto_1", "back", "why?")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, manned(startingAt(t, "code")))
			w.create("sto_1", Created{})
			if leaves.step != "code" {
				w.must(w.book.Move("sto_1", leaves.step, "", "wait", owner))
			}
			w.asks("sto_1", toAllow())
			w.replies("sto_1", "once", "")
			if r := w.item("sto_1").Replied; r.Permission("sto_1") == "" {
				t.Fatalf("it was not allowed: %+v", r)
			}
			leaves.do(w)
			if _, had := w.runs("sto_1"); had != "" {
				t.Errorf("the run has\n%s", had)
			}
		})
	}
}

func TestAnActThatWasRefusedIsNotAskedForAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.asks("sto_1", toAllow())
	first := w.called("sto_1").ID
	w.replies("sto_1", "no", "keep them until March")
	same := toAllow()
	same.Title, same.Reason, same.Refused = "Another title", "another reason", "another end"
	same.Act, same.Target, same.Command = " delete  every\nPICTURE ", "The bucket", "rm  --all Bucket\n"
	want := "the same act was refused before: ann answered action " + strconv.FormatUint(first, 10) + " with no at " + w.now().Format(time.RFC3339) + ": keep them until March"
	_, err := w.book.Ask("sto_1", *same, orchestrator)
	w.refused(err, want)
	w.reports["coder"] = []Report{{Call: same}, {Verdict: Cannot, Reason: "enough"}}
	w.settle()
	if moves := w.moves("sto_1"); len(moves) == 0 || !strings.HasSuffix(moves[0].Reason, want) {
		t.Fatalf("the step that asked again moved so: %+v\n%s", moves, w.history("sto_1"))
	}
	if _, err := w.book.Ask("sto_1", *same, orchestrator); err == nil {
		t.Error("after a move the act can be asked for again")
	}
	w.create("sto_2", Created{})
	w.asks("sto_2", same)
	w.back(w.given("sto_2", "no"))
	w.replies("sto_2", "back", "why?")
	w.asks("sto_2", same)
	w.replies("sto_2", "no", "")
	for _, other := range []func(*Call){func(c *Call) { c.Act = "Copy every picture" }, func(c *Call) { c.Target = "another bucket" }, func(c *Call) { c.Command = "rm --all bucket" }} {
		c := toAllow()
		other(c)
		w.asks("sto_2", c)
		w.replies("sto_2", "once", "")
	}
}

func TestAnActionOfATrialNeitherReachesTheOperatorNorTakesTheRoomOfAnother(t *testing.T) {
	t.Parallel()
	const nobody = "try_1 is a trial, and nothing of it is asked of the operator"
	try := func(set, tried *Set) *world {
		w := newWorld(t, allows(set, "aaa", "approval"))
		tried.Source = "bbb"
		w.try("try_1", tried, Created{})
		w.reports["coder"] = []Report{{Call: toDo()}}
		w.settle()
		w.create("sto_1", Created{})
		w.asks("sto_1", toDo())
		return w
	}
	w := try(allowing(startingAt(t, "code"), 1), startingAt(t, "code"))
	w.isFor("try_1", ForOrchestrator)
	w.isFor("sto_1", ForPerson)
	if open := w.called("sto_1"); open.For != ForPerson {
		t.Fatalf("the action of the story %s", open.Awaits())
	}
	action := w.called("try_1").ID
	w.refused(w.book.Reply(action, "done", "", owner), "is not for this now")
	w.refused(w.book.Release(action, "the account", orchestrator), nobody)
	w.refused(w.book.Withdraw(action, "", orchestrator), "with a reason")
	w.must(w.book.Withdraw(action, "do it yourself", orchestrator))
	if r := w.item("try_1").Refused; r == nil || r.Note != "do it yourself" || len(w.due(KindAgent, "try_1")) != 1 {
		t.Errorf("the step is told %+v, and %v is due", r, w.kinds("try_1"))
	}

	w = try(firstly(startingAt(t, "code")), firstly(startingAt(t, "code")))
	action = w.called("try_1").ID
	w.refused(w.book.Release(action, "the account", orchestrator), nobody)
	w.must(w.book.Reply(action, "done", "I know", orchestrator))
	if r := w.item("try_1").Replied; r == nil || !r.Orchestrator {
		t.Errorf("the step is given %+v", r)
	}
	_, err := w.book.Ask("try_1", *toDo(), orchestrator)
	w.must(err)
	w.must(w.book.Withdraw(w.called("try_1").ID, "it is settled", orchestrator))

	w = newWorld(t, allows(firstly(smallFlow(t, "", tryOut+waysOut)), "aaa", "ends"))
	w.trialOf("try_1", "bbb", tryOut+waysOut)
	w.stays("try_1")
	w.must(w.book.Move("try_1", "sold", "", "enough", owner))
	w.settle()
	w.refused(w.book.Release(w.question("try_1").ID, "yes it is right", orchestrator), nobody)
}
