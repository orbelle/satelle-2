package engine

import (
	"context"
	"reflect"
	"testing"
)

func TestWhereAnAnswerWithoutWordsLeadsIsWhereTheItemThenGoes(t *testing.T) {
	t.Parallel()
	const goes, stays = "The story goes to step ", "The story stays at step read"
	starts := func(gate string) func(*world) Action {
		return func(w *world) Action { return w.startsGate("sto_1", gate) }
	}
	aside := []Route{{From: []string{"read"}, To: "aside", By: []string{"owner"}, Gates: [][]string{{"word"}}}}
	yard := func(set *Set) {
		flow := set.Workflows["paper"]
		flow.Waits = "yard"
		set.Workflows["paper"] = flow
	}
	type leads struct{ says, to string }
	for name, c := range map[string]struct {
		step    Step
		routes  []Route
		change  func(*Set)
		asks    func(*world) Action
		yes, no leads
	}{
		"the work of a step": {step: Step{Person: "owner", Pass: "kept", Fail: "back"}, asks: starts(""),
			yes: leads{goes + "kept.", "kept"}, no: leads{goes + "back.", "back"}},
		"another gate of the group is open": {step: Step{Gates: [][]string{{"word", "count"}}, Pass: "kept", Fail: "back"},
			yes: leads{goes + "kept once these pass: gate count.", "kept"}, no: leads{goes + "back once these have answered: gate count.", "back"}},
		"a gate comes later": {step: Step{Gates: [][]string{{"word"}, {"count"}}, Pass: "kept", Fail: "back"},
			yes: leads{goes + "kept once these pass: gate count.", "kept"}, no: leads{goes + "back.", "back"}},
		"another gate of the group has failed": {step: Step{Gates: [][]string{{"word", "count"}}, Pass: "kept", Fail: "back"},
			asks: func(w *world) Action {
				w.must(w.book.Finish(w.startsGate("sto_1", "count").Answer(Failed, "it is short"), satelle))
				return w.startsGate("sto_1", "word")
			},
			yes: leads{goes + "back, because count failed: it is short.", "back"}, no: leads{goes + "back.", "back"}},
		"a gate and a queue": {step: Step{Gates: [][]string{{"word"}, {"count"}}, Queue: "cart", Pass: "kept", Fail: "back"},
			yes: leads{goes + "kept once these pass: gate count, queue cart.", ""}, no: leads{goes + "back.", "back"}},
		"a gate before the work": {step: Step{Needs: []string{"word"}, Command: "it", Pass: "kept", Fail: "back"},
			yes: leads{goes + "kept once these pass: the work of the step.", "kept"}, no: leads{goes + "back.", "back"}},
		"a gate that is skipped": {step: Step{Gates: [][]string{{"word"}, {"rare"}}, Pass: "kept", Fail: "back"},
			yes: leads{goes + "kept.", "kept"}, no: leads{goes + "back.", "back"}},
		"the last round that hold allows": {step: Step{Gates: [][]string{{"word"}}, Pass: "kept", Fail: "read", Hold: &Hold{Rounds: 1, To: "held"}},
			yes: leads{goes + "kept.", "kept"}, no: leads{goes + "held.", "held"}},
		"the step fails to itself": {step: Step{Gates: [][]string{{"word"}}, Pass: "kept", Fail: "read"},
			yes: leads{goes + "kept.", "kept"}, no: leads{"The story begins step read again.", "read"}},
		"no way on": {step: Step{Gates: [][]string{{"word"}}}, routes: []Route{{From: []string{"read"}, To: "yard", By: []string{"owner"}}},
			yes: leads{stays + " and waits for a move to yard by owner.", ""}, no: leads{stays + " until it changes.", ""}},
		"a move that was asked for": {step: Step{}, routes: aside,
			asks: func(w *world) Action {
				w.must(w.book.Move("sto_1", "aside", "", "no use", owner))
				return w.startsGate("sto_1", "word")
			},
			yes: leads{goes + "aside.", "aside"}, no: leads{stays + ", and the move to aside is declined.", ""}},
		"a move asked for after the question": {step: Step{Gates: [][]string{{"word"}}, Pass: "kept", Fail: "back"}, routes: aside,
			asks: func(w *world) Action {
				a := w.startsGate("sto_1", "word")
				w.must(w.book.Move("sto_1", "aside", "", "no use", owner))
				return a
			},
			yes: leads{goes + "aside once these pass: gate word.", ""}, no: leads{goes + "aside once these pass: gate word.", ""}},
		"a gate that judges the room": {step: Step{Gates: [][]string{{"word"}, {"room"}}, Pass: "yard", Fail: "back"}, change: yard,
			yes: leads{goes + "yard once these pass: gate room.", "yard"}, no: leads{goes + "back.", "back"}},
		"no place at the next step": {step: Step{Gates: [][]string{{"word"}}, Pass: "yard", Fail: "back"},
			change: func(set *Set) {
				yard(set)
				set.Waiting = &Waiting{Min: 1, Max: 1, Last: 1, Window: 1}
			},
			asks: func(w *world) Action {
				w.must(w.book.Finish(w.startsGate("sto_1", "word").Answer(Passed, ""), owner))
				w.settle()
				w.at("sto_1", "yard")
				w.create("sto_2", Created{})
				w.read("sto_2")
				return w.startsGate("sto_2", "word")
			},
			yes: leads{stays + " until there is a place at step yard, and goes there then.", ""}, no: leads{goes + "back.", "back"}},
	} {
		if c.asks == nil {
			c.asks = starts("word")
		}
		for i, answer := range []Verdict{Passed, Failed} {
			want := []leads{c.yes, c.no}[i]
			t.Run(name+", "+string(answer), func(t *testing.T) {
				t.Parallel()
				set := &Set{Workflows: map[string]Workflow{
					"paper": {Name: "paper", Start: "read", Routes: c.routes, Steps: map[string]Step{"read": c.step, "back": {Person: "owner", Pass: "read"},
						"yard": {Person: "owner", Pass: "kept"}, "held": {Park: true}, "kept": {End: true}, "aside": {End: true}}},
					"cartload": {Name: "cartload", Start: "load", Steps: map[string]Step{"load": {Command: "it", Pass: "sent"}, "sent": {End: true, Carried: "pass"}}}},
					Gates:  map[string]Gate{"word": {Person: "owner"}, "count": {Command: "it"}, "rare": {Command: "it", When: When{Tag: "rare"}}, "room": {Command: "it", Room: 1}},
					Queues: map[string]Queue{"cart": {Workflow: "cartload", Start: "person", Min: 1}}, Rules: Rules{Default: "paper"}}
				if c.change != nil {
					c.change(set)
				}
				w := newWorld(t, manned(set))
				w.loop.Runners[KindCommand] = fake(func(_ context.Context, a Action) Report {
					r := Report{Verdict: Passed}
					if a.Gate == "room" {
						r.Answer = RoomFree
					}
					return r
				})
				w.create("sto_1", Created{})
				w.read("sto_1")
				a := c.asks(w)
				applied, state := w.fold()
				_, before := w.fold()
				says := Wordless(applied, state, w.now(), a.Item, state.Items[a.Item].Open[key(a.Gate, a.Part)]).Options[i].Follows
				if says != want.says {
					t.Errorf("it says %q, and not %q", says, want.says)
				}
				if !reflect.DeepEqual(state, before) {
					t.Error("asking where an answer leads changes the state")
				}
				w.must(w.book.Finish(a.Answer(answer, "as I say"), owner))
				w.settle()
				to := ""
				if moves := w.moves(a.Item); len(moves) != 0 {
					to = moves[0].To
				}
				if to != want.to {
					t.Errorf("it goes to %q, and not to %q\n%s", to, want.to, w.history(a.Item))
				}
				if want.to == "" {
					w.at(a.Item, "read")
				}
			})
		}
	}
}
