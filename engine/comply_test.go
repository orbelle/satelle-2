package engine

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func songs(change func(*Set)) *Set {
	set := &Set{
		Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
			"verse":  {Gates: [][]string{{"pair", "metre", "wet"}}, Pass: "chorus", Fail: "verse"},
			"chorus": {Gates: [][]string{{"tune"}}, Pass: "coda", Fail: "verse"},
			"coda":   {Command: "hum", Pass: "sung", Fail: "chorus"},
			"sung":   {End: true},
			"binned": {End: true},
		}, Routes: []Route{
			{From: []string{"verse"}, To: "chorus", By: []string{"owner"}},
			{From: []string{"verse"}, To: "coda", By: []string{"orchestrator"}, Gates: [][]string{{"leave"}}},
			{From: []string{Any}, To: "binned", Gates: [][]string{{"metre", "leave"}}},
		}}},
		Gates: map[string]Gate{
			"pair":  {Review: "listen", Agents: []string{"alto", "bass"}, Combine: "all"},
			"metre": {Command: "count", Carry: true},
			"wet":   {Command: "soak", When: When{Tag: "rain"}},
			"tune":  {Command: "hum"},
			"leave": {Command: "ask"},
		},
		Rules: Rules{Default: "song"},
	}
	if change != nil {
		change(set)
	}
	return set
}

func singing(t *testing.T, set *Set) *world {
	t.Helper()
	w := newWorld(t, set)
	w.must(w.book.Create("sto_1", Created{Revision: Revision{ID: "one", Change: "same"}}, owner))
	return w
}

func (w *world) verse() {
	w.t.Helper()
	w.end(w.begin("pair", 0), Passed)
	w.end(w.begin("pair", 1), Passed)
	w.end(w.begin("metre", 0), Passed)
	w.begin("wet", 0)
}

func (w *world) chorus() {
	w.t.Helper()
	w.end(w.begin("tune", 0), Passed)
	w.took("move")
}

func (w *world) coda() {
	w.t.Helper()
	w.end(w.begin("", 0), Passed)
	w.took("move")
}

func (w *world) sing() {
	w.t.Helper()
	w.verse()
	w.took("move")
	w.chorus()
	w.coda()
	w.at("sto_1", "sung")
}

func signedAndReleased(t *testing.T) *world { return signedBy(t, owner) }

func signedBy(t *testing.T, by Actor) *world {
	t.Helper()
	set := loaded(t, factoryDir)
	set.People = map[string][]string{owner.Name: owner.Roles}
	w := newWorld(t, set)
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.until("sto_1", "approval")
	w.must(w.book.Finish(w.item("sto_1").Open["owner#0"].Answer(Passed, "I have read it"), by))
	w.until("sto_1", "done")
	return w
}

func (w *world) breaches(id string, events []ledger.Event) []Breach {
	w.t.Helper()
	w.must(ledger.Verify(events))
	applied, state, err := Fold(events)
	w.must(err)
	mine := slices.DeleteFunc(slices.Clone(events), func(e ledger.Event) bool {
		it := state.Items[e.Subject]
		return e.Subject != id && (it == nil || !it.IsTask())
	})
	trail := NewTrail(id)
	for _, e := range mine {
		gate := ""
		if e.Operation == OpFinished {
			w.must(with(e, func(v Result) { gate = v.Gate }))
		}
		trail.Follow(applied, e, e.Actor == owner.Name || applied.Answers(e, applied.set(state.Items[id].Version).Gates[gate]))
	}
	return trail.Breaches()
}

type retold struct {
	t      *testing.T
	events []ledger.Event
}

func (r *retold) find(op, item, gate, step string) int {
	r.t.Helper()
	for i, e := range slices.Backward(r.events) {
		if e.Operation == op && e.Subject == item && e.Station == step && r.fields(i)["Gate"] == any(gate) || gate == "" && e.Operation == op && e.Subject == item && e.Station == step && r.fields(i)["Gate"] == nil {
			return i
		}
	}
	r.t.Fatalf("there is no %s of %s at %s with gate %q", op, item, step, gate)
	return 0
}

func (r *retold) fields(i int) (fields map[string]any) {
	r.t.Helper()
	if err := json.Unmarshal([]byte(r.events[i].Evidence), &fields); err != nil {
		r.t.Fatal(err)
	}
	return fields
}

func (r *retold) says(i int, change map[string]any) {
	r.t.Helper()
	fields := r.fields(i)
	maps.Copy(fields, change)
	evidence, err := json.Marshal(fields)
	if err != nil {
		r.t.Fatal(err)
	}
	r.events[i].Evidence = string(evidence)
}

func (r *retold) drops(from, to int) { r.events = slices.Delete(r.events, from, to) }

func (r *retold) adds(at int, op, step string, payload any) {
	r.t.Helper()
	evidence, err := json.Marshal(payload)
	if err != nil {
		r.t.Fatal(err)
	}
	e := r.events[at-1]
	e.Operation, e.Subject, e.Station, e.Session, e.Evidence = op, "sto_1", step, "", string(evidence)
	r.events = slices.Insert(r.events, at, e)
}

func (r *retold) byHand(to, by string) {
	r.t.Helper()
	at := r.find(OpMoved, "sto_1", "", "verse")
	r.events = r.events[:at+1]
	r.says(at, map[string]any{"To": to, "Cause": CauseRequest, "By": by, "Role": by})
}

func (r *retold) linked() (events []ledger.Event) {
	for _, e := range r.events {
		events = ledger.Append(events, e)
	}
	return events
}

func stoodAndKept(t *testing.T) *world {
	t.Helper()
	w := guards(t, nil)
	w.must(w.book.Revise("sto_1", changedAs("two", guarded, beside), satelle))
	w.decides("sto_1", "yes", "it is safe")
	w.must(w.book.Revise("sto_1", changedAs("three", "deploy/a base other patch2"), satelle))
	w.decides("sto_1", "no", "not so")
	w.must(w.book.Revise("sto_1", changedAs("four", "deploy/a moved result patch"), satelle))
	w.does(KindStand, "sto_1")
	w.end(w.startsGate("sto_1", "count"), Passed)
	w.does(KindMove, "sto_1")
	return w
}

func TestEachKindOfBreachIsFoundInTheEvents(t *testing.T) {
	t.Parallel()
	sung := singing(t, songs(nil))
	sung.sing()
	released := signedAndReleased(t)
	binned := singing(t, songs(nil))
	binned.verse()
	binned.must(binned.book.Move("sto_1", "binned", "", "no", owner))
	binned.end(binned.begin("metre", 0), Passed)
	binned.end(binned.begin("leave", 0), Passed)
	binned.took("move")
	stood := stoodAndKept(t)
	revision := released.item("sto_1").Revision.ID
	finished := func(gate, step string, change map[string]any) func(*retold) {
		return func(r *retold) { r.says(r.find(OpFinished, "sto_1", gate, step), change) }
	}
	lost := func(op, item, gate, step string) func(*retold) {
		return func(r *retold) { i := r.find(op, item, gate, step); r.drops(i, i+1) }
	}
	for name, c := range map[string]struct {
		w    *world
		do   func(*retold)
		want Breach
	}{
		"a gate has no result":           {released, lost(OpFinished, "sto_1", "vet", "code"), Breach{"code", "gate vet has no pass for revision " + revision}},
		"a gate said no last":            {released, finished("vet", "code", map[string]any{"Verdict": Failed}), Breach{"code", "gate vet has no pass for revision " + revision}},
		"a gate passed another revision": {released, finished("vet", "code", map[string]any{"Revision": "elsewhere"}), Breach{"code", "gate vet has no pass for revision " + revision}},
		"a yes stood for files that are changed otherwise": {stood, func(r *retold) {
			r.says(r.find(OpRevised, "sto_1", "", "read"), map[string]any{"Files": []FileChange{{From: "base", To: "other", Patch: "patch3"}}})
		}, Breach{"read", "gate must-hold has no pass by owner for revision four"}},
		"another answer stood than the last yes": {stood, func(r *retold) {
			r.says(r.find(OpStood, "sto_1", "must-hold", "read"), map[string]any{"Stood": Stood{Event: 1}})
		}, Breach{"read", "gate must-hold has no pass by owner for revision four"}},
		"one of two reviewers has no result": {sung, lost(OpFinished, "sto_1", "pair", "verse"), Breach{"verse", "gate pair has no pass for revision one"}},
		"the change is the same, and no carry": {sung, func(r *retold) {
			r.adds(r.find(OpMoved, "sto_1", "", "chorus"), OpRevised, "chorus", Revision{ID: "two", Change: "same"})
		}, Breach{"chorus", "gate tune has no pass for revision two"}},
		"the work has no result": {released, lost(OpFinished, "sto_1", "", "pr"), Breach{"pr", "the work of the step did not pass"}},
		"the work failed":        {sung, finished("", "coda", map[string]any{"Verdict": Failed}), Breach{"coda", "the work of the step did not pass"}},
		"the work was done before another commit was handed in": {released, func(r *retold) {
			code := handedCode()
			r.adds(r.find(OpMoved, "sto_1", "", "code"), OpReceived, "code", received{From: "req_1", Code: &code})
		}, Breach{"code", "the work of the step did not pass"}},
		"a pass leads past a step": {sung, func(r *retold) {
			at := r.find(OpMoved, "sto_1", "", "verse")
			r.events = r.events[:at+1]
			r.says(at, map[string]any{"To": "coda"})
		}, Breach{"verse", "no route leads to coda"}},
		"a move by hand past the steps":               {sung, func(r *retold) { r.byHand("sung", "owner") }, Breach{"verse", "no route leads to sung for owner"}},
		"a move by somebody the route does not name":  {sung, func(r *retold) { r.byHand("chorus", "bo") }, Breach{"verse", "no route leads to chorus for bo"}},
		"a move by hand that asked no gate":           {sung, func(r *retold) { r.byHand("coda", "orchestrator") }, Breach{"verse", "the route to coda has no pass of gate leave"}},
		"a gate of a route passed before the request": {binned, lost(OpFinished, "sto_1", "metre", "verse"), Breach{"verse", "the route to binned has no pass of gate metre"}},
		"a step is skipped that was to be done":       {sung, func(r *retold) { r.says(r.find(OpMoved, "sto_1", "", "chorus"), map[string]any{"Cause": CauseSkip}) }, Breach{"chorus", "it was skipped, and its condition is met"}},
		"a gate is skipped that was to judge": {sung, func(r *retold) {
			r.says(r.find(OpCreated, "sto_1", "", "verse"), map[string]any{"Tags": []string{"rain"}})
		}, Breach{"verse", "gate wet has no pass for revision one"}},
		"a person answered whom the gate does not name": {released, func(r *retold) { r.events[r.find(OpFinished, "sto_1", "owner", "approval")].Actor = bystander.Name },
			Breach{"approval", "gate owner has no pass by owner for revision " + revision}},
		"the orchestrator answered a gate that does not let it": {released, func(r *retold) {
			at := r.find(OpFinished, "sto_1", "owner", "approval")
			r.events[at].Actor, r.events[at].ActorKind = orchestrator.Name, orchestrator.Kind
			r.says(at, map[string]any{"ByRole": Orchestrator})
		}, Breach{"approval", "gate owner has no pass by owner for revision " + revision}},
		"it began at another step": {sung, func(r *retold) {
			first, moved := r.find(OpCreated, "sto_1", "", "verse"), r.find(OpMoved, "sto_1", "", "verse")
			r.events[first].Station = "chorus"
			r.drops(first+1, moved+1)
		}, Breach{"verse", "it began at chorus, and not here"}},
		"a move is not there":                     {sung, lost(OpMoved, "sto_1", "", "verse"), Breach{"verse", "no move leads from here to chorus, where it went on"}},
		"it left the queue and nothing landed it": {released, lost(OpMoved, "tsk_00000001", "", "deploy"), Breach{"approved", "no task of queue release landed it"}},
		"the task landed another revision": {released, func(r *retold) {
			r.says(r.find(OpCreated, "tsk_00000001", "", "merge"), map[string]any{"Carries": []Carried{{"sto_1", Revision{ID: "elsewhere"}}}})
		}, Breach{"approved", "revision elsewhere landed, and it is not the one that passed"}},
		"the revision changed after the last gate": {sung, func(r *retold) { r.adds(r.find(OpMoved, "sto_1", "", "coda"), OpRevised, "coda", Revision{ID: "two"}) }, Breach{"chorus", "revision two landed, and it is not the one that passed"}},
	} {
		if got := c.w.breaches("sto_1", c.w.store.events); len(got) != 0 {
			t.Fatalf("%s: before the change there is %+v", name, got)
		}
		r := &retold{t, slices.Clone(c.w.store.events)}
		c.do(r)
		if got := c.w.breaches("sto_1", r.linked()); !slices.Equal(got, []Breach{c.want}) {
			t.Errorf("%s: found\n%+v\nand not\n%+v", name, got, c.want)
		}
	}
	applied, _ := sung.fold()
	events := slices.Clone(sung.store.events)
	events[len(events)-1].Evidence = "{"
	trail := NewTrail("sto_1")
	for _, e := range events {
		trail.Follow(applied, e, true)
	}
	if got := trail.Breaches(); len(got) != 1 || got[0].Step != "coda" || !strings.Contains(got[0].Missing, "cannot be read") {
		t.Errorf("an event that cannot be read is found as %+v", got)
	}
}

func TestAStoryThatKeptToItsWorkflowHasNoBreach(t *testing.T) {
	t.Parallel()
	released := func(set *Set, before func(*world)) func(*testing.T) *world {
		return func(t *testing.T) *world {
			w := newWorld(t, set)
			before(w)
			w.create("sto_1", Created{})
			w.until("sto_1", "done")
			return w
		}
	}
	reviewers := func(combine string, verdicts ...Verdict) func(*testing.T) *world {
		return func(t *testing.T) *world {
			set := loaded(t, edited(t, "factory.toml", "review = \"plan-review\"\nagents = [\"reviewer\"]",
				"review = \"plan-review\"\nagents = [\"reviewer\", \"reviewer\", \"other\"]\ncombine = \""+combine+"\""))
			return released(set, func(w *world) { w.judges("plan-review", verdicts...) })(t)
		}
	}
	for name, run := range map[string]func(*testing.T) *world{
		"straight on":                  released(loaded(t, factoryDir), func(*world) {}),
		"a person whom the gate names": signedAndReleased,
		"that person under the user name of another machine": func(t *testing.T) *world {
			return signedBy(t, Actor{Name: "laptop", Kind: owner.Kind, Roles: owner.Roles, SignedIn: owner.Name})
		},
		"the orchestrator where the gate lets it": func(t *testing.T) *world {
			w := entrusted(t, nil)
			w.must(w.book.Reply(w.puts("sto_1").ID, "yes", "it is safe", orchestrator))
			w.end(w.startsGate("sto_1", "count"), Passed)
			w.does(KindMove, "sto_1")
			return w
		},
		"a gate said no":         released(loaded(t, factoryDir), func(w *world) { w.exits("vet", 1) }),
		"a step failed":          released(loaded(t, factoryDir), func(w *world) { w.exits("pr", 1) }),
		"one of three reviewers": reviewers("any", Failed, Failed, Passed),
		"two of three reviewers": reviewers("majority", Passed, Failed, Passed),
		"an answer from outside": func(t *testing.T) *world {
			w := newWorld(t, loaded(t, factoryDir))
			w.create("sto_1", Created{Workflow: "article"})
			w.until("sto_1", "sign-off")
			w.must(w.book.Finish(w.item("sto_1").Open["editor#0"].Answer(Passed, ""), owner))
			w.answer("sto_1", "yes")
			w.until("sto_1", "done")
			return w
		},
		"set aside after three rounds": func(t *testing.T) *world {
			w := newWorld(t, loaded(t, factoryDir))
			w.exits("vet", 1, 1, 1)
			w.create("sto_1", Created{})
			w.until("sto_1", "blocked")
			w.must(w.book.Move("sto_1", Prior, "", "mended", owner))
			w.until("sto_1", "done")
			return w
		},
		"on hold, and an action": func(t *testing.T) *world {
			w := newWorld(t, manned(startingAt(t, "code")))
			w.create("sto_1", Created{})
			w.asks("sto_1", toDecide())
			w.pause("sto_1")
			w.replies("sto_1", "2", "the blue")
			w.unpause("sto_1")
			w.until("sto_1", "done")
			return w
		},
		"sent back by its release": func(t *testing.T) *world {
			w := newWorld(t, loaded(t, factoryDir))
			for _, id := range []string{"sto_1", "sto_2"} {
				w.create(id, Created{})
			}
			w.write("sto_1", "change.txt", "integration-fault\n")
			w.until("sto_2", "done")
			w.until("sto_1", "done")
			if got := w.path("sto_1"); !strings.Contains(got, "approved fail code") {
				t.Fatalf("it was not sent back: %s", got)
			}
			return w
		},
		"taken along by a task": func(t *testing.T) *world {
			w := gathers(t)
			w.inQueue("sto_2", "sto_1")
			task := w.carriesOut(takes("sto_1"))
			w.settle()
			w.at(task, "done")
			w.at("sto_1", "done")
			return w
		},
		"moved by hand": func(t *testing.T) *world {
			w := singing(t, songs(nil))
			w.must(w.book.Move("sto_1", "chorus", "", "I know it", owner))
			w.chorus()
			w.coda()
			return w
		},
		"moved by hand past a gate": func(t *testing.T) *world {
			w := singing(t, songs(nil))
			w.must(w.book.Move("sto_1", "coda", "", "it is known", orchestrator))
			w.end(w.begin("leave", 0), Passed)
			w.took("move")
			w.coda()
			return w
		},
		"a step is skipped": func(t *testing.T) *world {
			w := singing(t, songs(func(set *Set) {
				chorus := set.Workflows["song"].Steps["chorus"]
				chorus.When = When{Tag: "loud"}
				set.Workflows["song"].Steps["chorus"] = chorus
			}))
			w.verse()
			w.took("move")
			w.took("move")
			w.coda()
			return w
		},
		"the change is the same, and carry": func(t *testing.T) *world {
			w := singing(t, songs(nil))
			w.end(w.begin("metre", 0), Passed)
			w.must(w.book.Revise("sto_1", Revision{ID: "two", Change: "same"}, owner))
			w.end(w.begin("pair", 0), Passed)
			w.end(w.begin("pair", 1), Passed)
			w.begin("wet", 0)
			w.took("move")
			w.chorus()
			w.coda()
			return w
		},
		"a yes stood, after a no for other files": stoodAndKept,
		"a reader gave no verdict for a move, and then was away for too long": func(t *testing.T) *world {
			w := newWorld(t, songs(func(set *Set) {
				set.Workflows["song"].Routes[2].Gates = [][]string{{"pair"}}
				pair := set.Gates["pair"]
				pair.AgentWait = Duration(30 * time.Minute)
				set.Gates["pair"] = pair
			}))
			w.create("sto_1", Created{})
			w.read("sto_1")
			w.verse()
			w.must(w.book.Move("sto_1", "binned", "", "no", owner))
			w.reports["listen"] = []Report{{Verdict: Passed}, unread("nothing"), atLimit(w, 1000*time.Hour)}
			w.loop.Author = limits(w, "")
			w.loop.Runners[KindCommand] = fake(func(context.Context, Action) Report { return Report{Verdict: Passed} })
			w.settle()
			w.pass(31 * time.Minute)
			w.settle()
			if it := w.item("sto_1"); len(it.Unread) != 1 {
				t.Fatalf("no reader ended without a verdict\n%s", w.history("sto_1"))
			}
			w.at("sto_1", "sung")
			return w
		},
		"ended through a gate when no route was open to anybody": func(t *testing.T) *world {
			w := newWorld(t, parking())
			w.parks("sto_1")
			w.applies(withoutAdmin(nil))
			w.must(w.book.Move("sto_1", "closed", "", "no", w.person("ann")))
			w.end(w.startsGate("sto_1", "leave"), Passed)
			w.does(KindMove, "sto_1")
			return w
		},
		"reworded on its way": func(t *testing.T) *world {
			w := singing(t, songs(nil))
			w.verse()
			w.must(w.book.Reword("sto_1", Created{Title: "another", Tags: []string{"rain"}}, owner))
			w.end(w.begin("wet", 0), Passed)
			w.end(w.begin("pair", 0), Passed)
			w.end(w.begin("pair", 1), Passed)
			w.end(w.begin("metre", 0), Passed)
			w.took("move")
			w.chorus()
			w.coda()
			return w
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := run(t)
			if it := w.item("sto_1"); !it.Ended {
				t.Fatalf("it is at %s", it.Step)
			}
			if got := w.breaches("sto_1", w.store.events); len(got) != 0 {
				t.Errorf("found %+v\n%s", got, w.history("sto_1"))
			}
		})
	}
}

func TestEachStepIsJudgedByTheVersionUnderWhichItRan(t *testing.T) {
	t.Parallel()
	stricter := func(set *Set) {
		set.Gates["loud"] = Gate{Command: "shout"}
		verse := set.Workflows["song"].Steps["verse"]
		verse.Gates = append(verse.Gates, []string{"loud"})
		set.Workflows["song"].Steps["verse"] = verse
	}
	recount := func(set *Set) { set.Gates["metre"] = Gate{Command: "recount", Carry: true} }
	shorter := func(set *Set) {
		steps := set.Workflows["song"].Steps
		delete(steps, "chorus")
		verse, coda := steps["verse"], steps["coda"]
		verse.Pass, coda.Fail = "coda", "verse"
		steps["verse"], steps["coda"] = verse, coda
		flow := set.Workflows["song"]
		flow.Routes = flow.Routes[1:]
		set.Workflows["song"] = flow
	}
	found := func(when string, w *world, events []ledger.Event, want ...Breach) {
		t.Helper()
		if got := w.breaches("sto_1", events); !slices.Equal(got, want) {
			t.Errorf("%s: found %+v and not %+v", when, got, want)
		}
	}

	later := singing(t, songs(nil))
	later.verse()
	later.took("move")
	later.applies(songs(stricter))
	later.took("adopt")
	later.chorus()
	later.coda()
	found("a gate came after the step was done", later, later.store.events)

	strict := singing(t, songs(stricter))
	strict.verse()
	strict.end(strict.begin("loud", 0), Passed)
	strict.took("move")
	strict.chorus()
	strict.coda()
	found("the gate judged", strict, strict.store.events)
	r := &retold{t, slices.Clone(strict.store.events)}
	i := r.find(OpFinished, "sto_1", "loud", "verse")
	r.drops(i, i+1)
	found("the gate was there and did not judge", strict, r.linked(), Breach{"verse", "gate loud has no pass for revision one"})

	recounted := singing(t, songs(nil))
	recounted.verse()
	recounted.applies(songs(recount))
	recounted.must(recounted.book.Adopt("sto_1", "", "count anew", owner))
	recounted.end(recounted.begin("metre", 0), Passed)
	recounted.took("move")
	recounted.chorus()
	recounted.coda()
	found("the changed gate judged again", recounted, recounted.store.events)
	r = &retold{t, slices.Clone(recounted.store.events)}
	i = r.find(OpFinished, "sto_1", "metre", "verse")
	r.drops(i, i+1)
	found("only the gate as it was before judged", recounted, r.linked(), Breach{"verse", "gate metre has no pass for revision one"})

	for step, want := range map[string][]Breach{"verse": nil, "coda": {{"chorus", "it was passed over, and the story went on at coda"}}} {
		w := singing(t, songs(nil))
		w.verse()
		w.took("move")
		w.begin("tune", 0)
		w.applies(songs(shorter))
		w.must(w.book.Adopt("sto_1", step, "the chorus is gone", owner))
		if step == "verse" {
			w.took("move")
		}
		w.coda()
		found("its step is gone and it goes on at "+step, w, w.store.events, want...)
	}

	for step, want := range map[string][]Breach{"intake": nil, "ready": {{"intake", "it was passed over, and the story went on at ready"}}} {
		w := newWorld(t, parking())
		w.jobs("sto_1")
		w.end(w.startsGate("sto_1", "shape"), Passed)
		w.must(w.book.Move("sto_1", "process", "", "wait", w.person("ann")))
		w.applies(withoutAdmin(nil))
		w.must(w.book.Adopt("sto_1", step, "nobody can move it", w.person("ann")))
		if step == "intake" {
			w.does(KindMove, "sto_1")
		}
		w.end(w.startsGate("sto_1", "sign"), Passed)
		w.does(KindMove, "sto_1")
		w.at("sto_1", "done")
		found("nobody could move it and it goes on at "+step, w, w.store.events, want...)
	}
}
