package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	inbox = "[steps.inbox]\ngates = [\"story-shape\"]\n\n[steps.backlog]\ngates = [\"integration\"]"
	leads = "[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\nby = [\"owner\"]\n\n[[route]]\nfrom = [\"plan\"]\nto = \"inbox\"\n\n[[route]]\nfrom = [\"*\"]\nto = \"blocked\""
	tight = "[waiting]\nmin = 1\nmax = 1\nlast = \"1d\"\nwindow = \"1d\"\ntags = [\"urgent\"]\n\n[depends]"
)

func holding(t *testing.T, changes ...string) *Set {
	t.Helper()
	return loaded(t, edited(t, append([]string{
		"delivery.toml", `start = "backlog"`, "start = \"inbox\"\nwaits = \"backlog\"",
		"delivery.toml", "[steps.backlog]\ngates = [\"story-shape\"]", inbox,
		"delivery.toml", "[[route]]\nfrom = [\"*\"]\nto = \"blocked\"", leads,
	}, changes...)...))
}

func (w *world) approve(id string) {
	w.t.Helper()
	w.must(w.book.Move(id, "backlog", "", "agreed", owner))
}

func (w *world) at(id, step string) {
	w.t.Helper()
	if got := w.item(id).Step; got != step {
		w.t.Fatalf("%s is at %s and not at %s\n%s", id, got, step, w.history(id))
	}
}

func (w *world) held(id string) Held {
	w.t.Helper()
	applied, state := w.fold()
	all := Holding(applied, state, w.now())
	i := slices.IndexFunc(all, func(h Held) bool { return h.ID == id })
	if i < 0 {
		w.t.Fatalf("%s is not held: %+v", id, all)
	}
	return all[i]
}

func (w *world) reworded(id string) (last Created) {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == id && e.Operation == OpReworded {
			last = Created{}
			w.must(json.Unmarshal([]byte(e.Evidence), &last))
		}
	}
	return last
}

func TestAC1StoriesWaitAtTheStepTheWorkflowNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{Tags: []string{"after:sto_1"}})
	w.settle()
	w.at("sto_1", "inbox")
	w.at("sto_2", "inbox")
	if got := w.held("sto_2").Awaits; got != "waits for a move to backlog by owner" {
		t.Errorf("before the step it %s", got)
	}
	w.approve("sto_2")
	w.settle()
	w.at("sto_2", "backlog")
	if due := w.due(KindWait, "sto_2"); len(due) != 1 || due[0].Reason != "waits for sto_1, which is at inbox" {
		t.Fatalf("%+v", due)
	}
	if i := w.intake(); i.Waiting != 1 {
		t.Fatalf("%+v", i)
	}
	w.refused(w.book.Move("sto_1", "backlog", "", "", owner), "no place at backlog: waiting to start: 1, limit: 1")
	w.refused(w.book.Move("sto_1", "backlog", "", "", bystander), "is for owner, and bo is not one")
}

func TestAC1AWaitsThatCannotWorkIsRefused(t *testing.T) {
	if _, err := Check(holding(t)); err != nil {
		t.Fatal(err)
	}
	for want, changes := range map[string][]string{
		`workflow delivery: waits names "nowhere", which is not a step to work at`: {`waits = "backlog"`, `waits = "nowhere"`},
		`workflow delivery: waits names "blocked", which is not a step to work at`: {`waits = "backlog"`, `waits = "blocked"`},
		"workflow delivery: its stories wait at backlog, and nothing leads there from inbox": {
			"[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\nby = [\"owner\"]\n\n", ""},
		"workflow delivery: step plan can be reached from inbox without going through backlog, where its stories wait, and from backlog too": {
			"[[route]]\nfrom = [\"plan\"]", "[[route]]\nfrom = [\"blocked\"]\nto = \"plan\"\n\n[[route]]\nfrom = [\"plan\"]"},
		"workflow delivery: step code can be reached from inbox without going through backlog, where its stories wait, and from backlog too": {
			"[[route]]\nfrom = [\"plan\"]", "[[route]]\nfrom = [\"*\"]\nto = \"code\"\n\n[[route]]\nfrom = [\"plan\"]"},
	} {
		if _, err := Check(holding(t, append([]string{"delivery.toml"}, changes...)...)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	if _, err := Load(edited(t, "factory.toml", "[gates.story-shape]", "waits = \"backlog\"\n\n[gates.story-shape]")); err == nil || !strings.Contains(err.Error(), "gives it no name") {
		t.Error(err)
	}
}

func TestAC2AHeldStoryIsNotCountedAndRaisingIsNeverRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
	}
	if i := w.intake(); i.Waiting != 0 || i.Limit != 1 {
		t.Fatalf("%+v", i)
	}
	w.approve("sto_1")
	w.create("sto_4", Created{})
	if i := w.intake(); i.Waiting != 1 {
		t.Fatalf("%+v", i)
	}
	w.refused(w.book.Create("art_1", Created{Workflow: "article"}, owner), "no new story is taken: waiting to start: 1, limit: 1")
}

func TestAC2AStoryThatDoesNotFitStaysWithTheReason(t *testing.T) {
	t.Parallel()
	const full = "no place at backlog: waiting to start: 1, limit: 1"
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight,
		"delivery.toml", "to = \"backlog\"\nby = [\"owner\"]", "to = \"backlog\"\nby = [\"owner\"]\ngates = [\"story-shape\"]"))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.create("sto_3", Created{Tags: []string{"urgent"}})
	w.settle()
	w.approve("sto_1")
	w.approve("sto_2")
	w.exits("integration", 1, 1, 1, 1)
	w.settle()
	in, out := "sto_1", "sto_2"
	if w.item(in).Step == "inbox" {
		in, out = out, in
	}
	one, two := w.item(in), w.item(out)
	if one.Step != "backlog" || two.Step != "inbox" || two.Request != nil || !strings.Contains(two.Declined, full) {
		t.Fatalf("%s %s %q\n%s", one.Step, two.Step, two.Declined, w.history(out))
	}
	if h := w.held(out); !strings.Contains(h.Declined, full) || !strings.Contains(h.Awaits, "waits for a place at backlog: waiting to start: 1") {
		t.Errorf("%+v", h)
	}
	w.refused(w.book.Move(out, "backlog", "", "", owner), full+", finished in the last 24h0m0s: 0; try again when 1 of them have gone on")
	w.approve("sto_3")
	w.settle()
	if moves := w.moves("sto_3"); len(moves) != 1 || moves[0].Reason != "agreed; let in above the limit, tag = urgent; waiting to start: 1, limit: 1, finished in the last 24h0m0s: 0" {
		t.Errorf("%+v", moves)
	}
}

func TestAC2AStoryThatGoesOnByItselfWaitsForAPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight, "delivery.toml", inbox, strings.Replace(inbox, "\n\n", "\npass = \"backlog\"\n\n", 1)))
	w.exits("integration", 1)
	w.create("sto_1", Created{Tags: []string{"after:sto_9"}})
	w.settle()
	w.create("sto_2", Created{})
	w.settle()
	w.at("sto_1", "backlog")
	w.at("sto_2", "inbox")
	if due := w.due(KindWait, "sto_2"); len(due) != 1 || !strings.Contains(due[0].Reason, "no place at backlog: waiting to start: 1, limit: 1") {
		t.Fatalf("%+v", due)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.settle()
	if got := w.path("sto_2"); !strings.HasPrefix(got, "inbox pass backlog") {
		t.Fatalf("it did not go on when there was room: %s", got)
	}
}

func TestAC2TheLastPlaceIsNotTakenByTwoMoves(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	book, err := Open(&overtaken{w.store, func() { w.approve("sto_1") }}, "host-2", w.now)
	w.must(err)
	w.refused(book.Move("sto_2", "backlog", "", "", owner), "no place at backlog: waiting to start: 1, limit: 1")
	w.at("sto_1", "backlog")
	w.at("sto_2", "inbox")
}

func TestAC2AnotherRepositoryWithoutAnInboxKeepsToTheLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight, "factory.toml", "[[workflows.rule]]", byRepository))
	w.create("sto_1", Created{Repository: "child"})
	w.create("sto_2", Created{Repository: "child"})
	w.approve("sto_1")
	w.refused(w.book.Reword("sto_2", Created{Repository: "site"}, owner), "no place at propose: waiting to start: 1, limit: 1")
	w.at("sto_2", "inbox")
	w.must(w.book.Reword("sto_2", Created{Repository: "site", Tags: []string{"urgent"}}, owner))
	w.at("sto_2", "propose")
	if got := w.reworded("sto_2").Reason; !strings.HasPrefix(got, "let in above the limit, tag = urgent; waiting to start: 1") {
		t.Errorf("the ledger says %q", got)
	}
}

func TestAC3AStoryIsGivenAnotherRepositoryUntilItLeavesTheStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t))
	stop := func(id string) { w.t.Helper(); w.must(w.book.Move(id, "blocked", "", "stop", owner)) }
	for id, prepare := range map[string]func(string){
		"sto_inbox":          func(string) {},
		"sto_inbox-parked":   stop,
		"sto_backlog":        w.approve,
		"sto_backlog-parked": func(id string) { w.approve(id); stop(id) },
	} {
		w.create(id, Created{Repository: "child"})
		prepare(id)
		w.must(w.book.Reword(id, Created{Title: "moved", Repository: "site"}, owner))
		if it := w.item(id); it.Repository != "site" || it.Step != "inbox" || it.Prior != "" || it.Revision.ID != "" {
			t.Errorf("%s: %+v", id, it)
		}
	}

	refused := func(when string) {
		t.Helper()
		err := w.book.Reword("sto_1", Created{Repository: "site"}, owner)
		if err == nil || !strings.Contains(err.Error(), "only a story that has not left step backlog is given another") {
			t.Errorf("%s: %v", when, err)
		}
	}
	w.reports["plan"] = []Report{{Verdict: Cannot, Reason: "no"}}
	w.create("sto_1", Created{Repository: "child"})
	w.approve("sto_1")
	w.until("sto_1", "blocked")
	refused("parked from plan")
	w.must(w.book.Move("sto_1", Prior, "", "", owner))
	refused("at plan")

	back := newWorld(t, holding(t, "delivery.toml", "pass = \"code\"\nfail = \"plan\"", "pass = \"code\"\nfail = \"backlog\""))
	back.reports["plan"] = []Report{{Verdict: Failed, Reason: "no"}}
	back.create("sto_1", Created{Repository: "child"})
	back.approve("sto_1")
	back.exits("integration", 0, 75)
	back.settle()
	if got := back.path("sto_1"); !strings.HasPrefix(got, "inbox request backlog pass plan fail backlog") {
		t.Fatal(got)
	}
	w = back
	refused("after it came back to the backlog")
}

func TestAC3AChangeAfterApprovalTakesItAway(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t))
	w.create("sto_1", Created{Title: "one", Repository: "child"})
	w.settle()
	change := func(title string) {
		t.Helper()
		before := w.ran("story-shape")
		w.must(w.book.Reword("sto_1", Created{Title: title, Repository: "child"}, owner))
		it := w.item("sto_1")
		if it.Step != "inbox" || it.Title != title || it.Repository != "child" || len(it.Results) != 0 || it.Prior != "" || w.reworded("sto_1").Reason != "changed since it was let in" {
			t.Fatalf("%+v\n%s", it, w.history("sto_1"))
		}
		w.settle()
		w.at("sto_1", "inbox")
		if w.ran("story-shape") != before+1 {
			t.Fatalf("%s: it was not judged again", title)
		}
	}
	w.approve("sto_1")
	change("two")
	w.approve("sto_1")
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	change("three")

	w.reports["plan"] = []Report{{Verdict: Cannot, Reason: "unclear"}}
	w.approve("sto_1")
	w.until("sto_1", "blocked")
	w.must(w.book.Move("sto_1", Prior, "", "", owner))
	w.must(w.book.Reword("sto_1", Created{Title: "later", Repository: "child"}, owner))
	w.at("sto_1", "plan")
	w.must(w.book.Move("sto_1", "inbox", "", "think again", owner))
	w.must(w.book.Reword("sto_1", Created{Title: "held", Repository: "child"}, owner))
	if got := w.reworded("sto_1"); got.Workflow != "" {
		t.Errorf("a held story has no approval to lose: %+v", got)
	}
	w.approve("sto_1")
	change("four")
}

func TestAC4AHeldStorySaysWhoRaisedItAndWhatWasJudged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t))
	w.exits("story-shape", 1)
	raised := w.now()
	w.create("sto_1", Created{Title: "one"})
	h := w.held("sto_1")
	if h.Title != "one" || h.Step != "inbox" || h.Raised != (Raised{By: "ann", Kind: "person", Host: "host-1", At: raised}) || h.Asks ||
		h.Said != "story-shape has not judged it yet" || h.Awaits != "waits for gate story-shape, then for a move to backlog by owner" ||
		!slices.Equal(h.To, []string{"backlog", "blocked", "cancelled"}) {
		t.Fatalf("%+v", h)
	}
	w.pass(time.Hour)
	w.settle()
	if h := w.held("sto_1"); !strings.HasPrefix(h.Said, "story-shape failed") || h.Awaits != "waits for a change" || !h.Asks {
		t.Fatalf("%+v", h)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "unclear", owner))
	if h := w.held("sto_1"); h.Step != "blocked" || !strings.HasPrefix(h.Said, "story-shape failed") || h.Awaits != "waits for a move to inbox" || !h.Asks || h.To[0] != "inbox" {
		t.Fatalf("%+v", h)
	}
	w.must(w.book.Move("sto_1", Prior, "", "", owner))
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	w.settle()
	if h := w.held("sto_1"); !strings.HasPrefix(h.Said, "story-shape passed") || h.Awaits != "waits for a move to backlog by owner" || !h.Asks || h.Raised.At != raised {
		t.Fatalf("%+v", h)
	}
	w.approve("sto_1")
	if applied, state := w.fold(); len(Holding(applied, state, w.now())) != 0 {
		t.Fatal("a story that was let in is held")
	} else if got := Awaits(applied, state, w.now(), "sto_1"); got != "sto_1 is at backlog and waits for gate integration" {
		t.Fatal(got)
	}
}

func (w *world) awaited(id string) string {
	w.t.Helper()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	for _, v := range Views(applied, state, due, w.now(), nil) {
		for _, e := range v.Entries {
			if e.ID == id {
				return v.Kind + " " + e.Asks
			}
		}
	}
	return ""
}

func TestAMoveIsForTheOrchestratorWhereTheWorkflowLetsItMove(t *testing.T) {
	t.Parallel()
	const agreed, back = "to = \"backlog\"\nby = [\"owner\"]", "[[route]]\nfrom = [\"blocked\"]\nto = \"@prior\"\n"
	stop := func(w *world) { w.must(w.book.Move("sto_1", "blocked", "", "stop", owner)) }
	for name, c := range map[string]struct {
		changes []string
		then    func(w *world)
		want    string
	}{
		"to a person or the orchestrator":      {[]string{agreed, `to = "backlog"` + "\n" + `by = ["owner", "orchestrator"]`}, nil, Orchestrator},
		"to anybody":                           {[]string{agreed, `to = "backlog"`}, nil, Orchestrator},
		"to a person, and both may cancel":     {nil, nil, Operator},
		"for a change":                         {nil, func(w *world) { w.exits("story-shape", 1) }, Orchestrator},
		"parked, with a way back for anybody":  {nil, stop, Orchestrator},
		"parked, with a way back for a person": {[]string{back, back + "by = [\"owner\"]\n"}, stop, Operator},
		"parked for a person":                  {[]string{"[steps.blocked]", "[steps.blocked]\nfor = \"person\""}, stop, Operator},
		"parked, and only to be cancelled":     {[]string{back, ""}, stop, Orchestrator},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if len(c.changes) != 0 {
				c.changes = append([]string{"delivery.toml"}, c.changes...)
			}
			w := newWorld(t, holding(t, c.changes...))
			w.create("sto_1", Created{})
			if c.then != nil {
				c.then(w)
			}
			w.settle()
			if got := w.awaited("sto_1"); got != InActions+" "+c.want {
				t.Errorf("it is in %q and waits for a move of the %s\n%s", got, c.want, w.history("sto_1"))
			}
		})
	}
	for want, changes := range map[string][]func(*Set){Operator: nil, Orchestrator: {lets}} {
		w := governedWorld(t, changes...)
		w.proposes("sto_1", toProcess("Another way"), w.person("ann"))
		w.settle()
		if got := w.awaited("sto_1"); got != InActions+" "+want {
			t.Errorf("a change of the process is in %q and waits for the %s", got, want)
		}
	}
	w := newWorld(t, holding(t, "delivery.toml", "[steps.blocked]", "[steps.blocked]\nfor = \"person\""))
	w.create("sto_1", Created{})
	stop(w)
	applied, state := w.fold()
	if state.Items["sto_1"].Run = (&Run{}); Mover(applied, state, "sto_1") != Operator {
		t.Error("a task of a schedule at a step for a person does not wait for the operator")
	}
}

func TestOnlyWorkThatFailedIsStoppedByAFault(t *testing.T) {
	t.Parallel()
	y := viewsYard(t, func(set *Set) {
		flow := set.Workflows["line"]
		flow.Steps["press"] = Step{Command: "build", Fail: "aside"}
		flow.Steps["strict"] = Step{Command: "build", Hold: &Hold{Rounds: 1, To: "shelf"}, Fail: "strict"}
		flow.Steps["again"] = Step{Command: "build", Fail: "loose"}
		for _, to := range []string{"press", "strict", "again"} {
			flow.Routes = append(flow.Routes, Route{From: []string{"yard"}, To: to})
		}
		set.Workflows["line"] = flow
	})
	check := func(when, id string, want bool) {
		t.Helper()
		applied, state := y.fold()
		if got := Faulted(applied, state, id); got != want {
			t.Errorf("%s: %s is stopped by a fault: %t\n%s", when, id, got, y.history(id))
		}
	}
	brings := func(id, step string) {
		t.Helper()
		y.create(id, Created{})
		y.must(y.book.Revise(id, Revision{ID: "made"}, satelle))
		y.must(y.book.Move(id, "yard", "", "in", owner))
		if step != "yard" {
			y.must(y.book.Move(id, step, "", "on", owner))
		}
	}
	ends := func(id string, verdict Verdict) {
		t.Helper()
		work := y.due(KindCommand, id)[0]
		y.must(y.book.Do(work, satelle, "host 1"))
		check("while it runs", id, false)
		y.must(y.book.Finish(work.Answer(verdict, "no"), satelle))
		y.must(y.book.Do(slices.Concat(y.due(KindMove, id), y.due(KindStay, id))[0], satelle, ""))
	}
	for _, c := range []struct {
		when, id, step string
		verdict        Verdict
		at             string
		want           bool
	}{
		{"a failure that leads to a parked step", "sto_press", "press", Failed, "aside", true},
		{"a failure that stays", "sto_loose", "loose", Failed, "loose", true},
		{"a check that cannot judge", "sto_cannot", "loose", Cannot, "aside", true},
		{"the last round of a hold", "sto_strict", "strict", Failed, "shelf", true},
		{"a failure that goes back to work", "sto_again", "again", Failed, "loose", false},
	} {
		brings(c.id, c.step)
		check("before it began", c.id, false)
		ends(c.id, c.verdict)
		y.at(c.id, c.at)
		check(c.when, c.id, c.want)
	}
	y.asks("sto_loose", toDo())
	check("with an open action", "sto_loose", false)
	y.must(y.book.Pause("sto_press", "", time.Time{}, "later", orchestrator))
	check("on hold", "sto_press", false)
	brings("sto_hand", "aside")
	check("moved to a parked step by hand", "sto_hand", false)

	full := newYard(t, 0)
	full.raise("sto_full")
	full.at("sto_full", "door")
	if applied, state := full.fold(); full.asked == nil || Faulted(applied, state, "sto_full") {
		t.Errorf("a full backlog is a fault, or was not asked: %v", full.asked)
	}
}
