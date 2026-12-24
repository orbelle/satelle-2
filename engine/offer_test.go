package engine

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) copied() *Book {
	w.t.Helper()
	book, err := Open(&memory{events: slices.Clone(w.store.events)}, "copy", w.now)
	w.must(err)
	return book
}

func (w *world) agrees(what string, people ...Actor) (moves, answers, starts int) {
	w.t.Helper()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	if len(people) == 0 {
		people = []Actor{owner, bystander}
	}
	for _, by := range append(people, orchestrator) {
		for _, id := range state.Order {
			it := state.Items[id]
			same := Created{Title: it.Title, Text: it.Text, Category: it.Category, Tags: it.Tags, Repository: it.Repository}
			if may, err := Rewordable(applied, state, id, by), w.copied().Reword(id, same, by); fmt.Sprint(may) != fmt.Sprint(err) {
				w.t.Errorf("AC3: %s: %s is offered to be changed with %v, and changing it says %v", what, id, may, err)
			}
			if may, err := Pausable(applied, state, id, by), w.copied().Pause(id, "", time.Time{}, "why", by); fmt.Sprint(may) != fmt.Sprint(err) {
				w.t.Errorf("%s: %s is offered to hold %s with %v, and holding it says %v", what, by.Name, id, may, err)
			}
			if may, err := Unpausable(applied, state, id, by), w.copied().Unpause(id, "", by); fmt.Sprint(may) != fmt.Sprint(err) {
				w.t.Errorf("%s: %s is offered to take the hold off %s with %v, and taking it off says %v", what, by.Name, id, may, err)
			}
			ways := Routes(applied, state, id, by)
			for to := range applied.Sets[it.Version].Workflows[it.Workflow].Steps {
				i := slices.IndexFunc(ways, func(way Way) bool { return way.To == to })
				if err := w.copied().Move(id, to, "", "", by); (err == nil) != (i >= 0 && len(ways[i].At) == 0) {
					w.t.Errorf("AC1: %s: %s takes %s to %s: %v, and is offered %+v", what, by.Name, id, to, err, ways)
				}
				if i < 0 {
					continue
				}
				moves++
				for _, at := range ways[i].At {
					w.must(w.copied().Move(id, to, at, "", by))
				}
			}
			for _, open := range it.Open {
				offered := slices.ContainsFunc(Asks(applied, it, by), func(a Attempt) bool { return a.Event() == open.Event() })
				if err := w.copied().Finish(open.Answer(Passed, ""), by); (err == nil) != offered {
					w.t.Errorf("AC1: %s: %s answers %s of %s: %v, and is asked %t", what, by.Name, open.Gate, id, err, offered)
				}
				if offered {
					answers++
				}
			}
		}
		for _, a := range due {
			if a.Item != "" {
				continue
			}
			a.Item = "tsk_new"
			err := w.copied().Start(a, by)
			if a.Kind == KindTask {
				if MayStart(applied, a, by) {
					w.t.Errorf("AC1: %s: a queue that starts by itself now is offered", what)
				}
			} else if (err == nil) != MayStart(applied, a, by) {
				w.t.Errorf("AC1: %s: %s starts %s: %v", what, by.Name, a.Queue, err)
			} else if err == nil {
				starts++
			}
		}
	}
	return moves, answers, starts
}

func TestAC1WhatIsOfferedIsWhatTheBookTakes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)))
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.create("sto_2", Created{})
	w.create("sto_3", Created{})
	if moves, _, _ := w.agrees("at the first step"); moves == 0 {
		t.Error("AC1: nothing is offered at the first step")
	}
	w.settle()
	w.must(w.book.Move("sto_3", "blocked", "", "stop", owner))
	if _, answers, starts := w.agrees("asked and queued"); answers == 0 || starts == 0 {
		t.Errorf("AC1: %d answers and %d starts are offered", answers, starts)
	}
	w.must(w.book.Pause("sto_1", "", time.Time{}, "why", orchestrator))
	w.agrees("a story is on hold")
	w.must(w.book.Unpause("sto_1", "", orchestrator))
	w.must(w.book.Move("sto_2", "cancelled", "", "no more", owner))
	if applied, state := w.fold(); len(Routes(applied, state, "sto_2", owner)) != 0 {
		t.Error("AC1: a route is offered while a move is judged")
	}
	w.agrees("a move is judged")
	set := loaded(t, edited(t, "delivery.toml", `[steps.approved]`, `[steps.waiting]`, "delivery.toml", `pass = "approved"`, `pass = "waiting"`,
		"factory.toml", `start = "auto"`, "start = \"auto\"\nby = [\"orchestrator\", \"bo\"]", "factory.toml", "min = 1", "min = 3"))
	_, err := w.book.Apply(set, owner)
	w.must(err)
	w.agrees("another workflow is applied")
	early, _ := waits(t, 1, KindEarly, "factory.toml", `start = "auto"`, "start = \"auto\"\nby = [\"orchestrator\", \"bo\"]")
	if _, _, starts := early.agrees("an early queue"); starts != 2 {
		t.Errorf("AC1: an early queue is offered to %d of the two that may start it", starts)
	}
	gone, _ := waits(t, 2, KindEarly, "factory.toml", "max = 5", "max = 4")
	gone.must(gone.book.Move("sto_1", "blocked", "", "stop", owner))
	_, err = gone.book.Apply(loaded(t, edited(t, "delivery.toml", `[steps.approved]`, `[steps.waiting]`, "delivery.toml", `pass = "approved"`, `pass = "waiting"`)), owner)
	gone.must(err)
	applied, state := gone.fold()
	ways := Routes(applied, state, "sto_1", owner)
	i := slices.IndexFunc(ways, func(way Way) bool { return way.To == "approved" })
	if i < 0 || !slices.Contains(ways[i].At, "waiting") || !slices.Contains(ways[i].At, "code") {
		t.Errorf("AC1: a story whose step is gone is offered %+v", ways)
	}
	gone.agrees("the step of a story is gone")

	back := newWorld(t, loaded(t, lookedAt(t)))
	back.waiting("sto_1")
	back.must(back.book.Move("sto_1", "cancelled", "", "no more", owner))
	if moves, _, _ := back.agrees("a route leaves the end"); moves == 0 {
		t.Error("AC5: the way back from an end is not offered")
	}
	_, err = back.book.Apply(loaded(t, lookedAt(t, "delivery.toml", "start = \"backlog\"", "start = \"first\"", "delivery.toml", "[steps.backlog]", "[steps.first]",
		"delivery.toml", "keep = \"backlog\"", "keep = \"first\"", "delivery.toml", "\"cancelled\"]\nto = \"backlog\"", "\"cancelled\"]\nto = \"first\"",
		"delivery.toml", "from = [\"backlog\"]", "from = [\"first\"]")), owner)
	back.must(err)
	back.agrees("the step to come back to is gone")

	kept := governedWorld(t)
	kept.leads()
	kept.asksProcess("req_1", "less of it", "cy")
	kept.agrees("stories of the process are for those with manage", kept.person("ann"), kept.person("bo"))
}

func TestAC3ThePeopleAreThoseOfTheAppliedSet(t *testing.T) {
	t.Parallel()
	set := loaded(t, edited(t))
	before := set.Version()
	set.People, set.Roles = map[string][]string{}, map[string][]string{}
	if set.Version() != before {
		t.Error("AC3: a factory that names nobody and describes no role has another version")
	}
	set.People = map[string][]string{"ann": {"owner"}, "bo": {}}
	w := newWorld(t, set)
	applied, _ := w.fold()
	for name, roles := range map[string][]string{"ann": {"owner", Orchestrator}, "bo": {Orchestrator}} {
		if by, named := applied.Person(name); !named || by.Name != name || by.Kind != ledger.KindPerson || !slices.Equal(by.Roles, roles) {
			t.Errorf("AC3: %s is %+v %t", name, by, named)
		}
	}
	if _, named := applied.Person("eve"); named {
		t.Error("AC3: somebody whom the factory does not name is one of its people")
	}
}

func TestAC4AnActIsRecordedOnceAndNotAfterItsStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t)))
	w.create("sto_1", Created{})
	by := func(n int) Actor {
		return Actor{Name: "ann", Kind: ledger.KindPerson, Roles: owner.Roles, Place: "web", Act: fmt.Sprint("act_", n)}
	}
	first := w.item("sto_1").EnteredBy
	w.refused(w.book.MoveSince("sto_1", 0, "blocked", "", "", by(1)), "sto_1 is now at backlog")
	w.must(w.book.MoveSince("sto_1", first, "blocked", "", "stop", by(1)))
	e := w.store.events[len(w.store.events)-1]
	if e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != "web" || e.Session != "act_1" {
		t.Errorf("AC2: the event is %+v", e)
	}
	w.refused(w.book.MoveSince("sto_1", first, "blocked", "", "stop", by(2)), "this was asked at an earlier step, and sto_1 is now at blocked")
	n := len(w.store.events)
	for _, book := range []*Book{w.book, w.another("host-2").Book} {
		if err := book.MoveSince("sto_1", w.item("sto_1").EnteredBy, "backlog", "", "", by(1)); !errors.Is(err, ErrDone) {
			t.Errorf("AC4: the same act again: %v", err)
		}
		if err := book.Note("web.refused", "sto_1", "x", by(1)); !errors.Is(err, ErrDone) {
			t.Errorf("AC4: a refusal of an act that is in the ledger: %v", err)
		}
	}
	w.must(w.book.Note("web.refused", "sto_1", "x", by(3)))
	if err := w.book.Note("web.refused", "sto_1", "x", by(3)); !errors.Is(err, ErrDone) || len(w.store.events) != n+1 {
		t.Errorf("AC4: a refusal is recorded twice: %v", err)
	}
	w.must(w.book.Move("sto_1", "backlog", "", "go on", owner))
}

func TestAC3AWordingThatWasChangedSinceIsNotOverwritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t)))
	w.create("sto_1", Created{Title: "one"})
	first := w.item("sto_1").Worded
	w.must(w.book.RewordSince("sto_1", first, Created{Title: "two"}, owner))
	w.refused(w.book.RewordSince("sto_1", first, Created{Title: "three"}, owner), "sto_1 was changed since this was asked")
	second := w.item("sto_1").Worded
	w.must(w.book.Describe("sto_1", "", []string{"seen"}, owner))
	w.refused(w.book.RewordSince("sto_1", second, Created{Title: "three"}, owner), "sto_1 was changed since this was asked")
	third := w.item("sto_1")
	_, err := w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, orchestrator)
	w.must(err)
	w.refused(w.book.RewordSince("sto_1", third.Said(), Created{Title: "three"}, owner), "sto_1 was changed since this was asked")
	fourth := w.item("sto_1")
	w.must(w.book.RewordSince("sto_1", fourth.Said(), Created{Title: "three"}, owner))
	if now := w.item("sto_1"); now.Title != "three" || first == 0 {
		t.Errorf("AC3: the story is %+v", now)
	}
	if applied, state := w.fold(); Rewordable(applied, state, "sto_9", owner) == nil {
		t.Error("AC3: a story that does not exist can be changed")
	}
}

func TestAC4AClientHasNoRoleOfThePerson(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`, "delivery.toml", `by = ["owner", "orchestrator"]`, `by = ["owner"]`)))
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.create("sto_2", Created{})
	client := Client("owner for ann", "ann")
	if client.Kind != ledger.KindAgent || client.is("owner") || client.is("ann") || !slices.Equal(client.Roles, []string{Orchestrator}) {
		t.Errorf("AC4: a client that is named like a role is %+v", client)
	}
	w.settle()
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	asked, started := 0, 0
	for _, id := range state.Order {
		it := state.Items[id]
		asked += len(Asks(applied, it, owner))
		if open := Asks(applied, it, client); len(open) != 0 {
			t.Errorf("AC4: a client is asked %+v", open)
		}
		for _, open := range Asks(applied, it, owner) {
			w.refused(w.copied().Finish(open.Answer(Passed, ""), client), "is for the person")
		}
		if way := func(o Way) bool { return o.To == "cancelled" }; !it.Ended && slices.ContainsFunc(Routes(applied, state, id, owner), way) == slices.ContainsFunc(Routes(applied, state, id, client), way) {
			t.Errorf("AC4: the route of the owner is open to a client as it is to the owner")
		}
	}
	for _, a := range due {
		if a.Item == "" && MayStart(applied, a, owner) {
			started++
			if MayStart(applied, a, client) {
				t.Errorf("AC4: a client may start %s", a.Queue)
			}
		}
	}
	if asked == 0 || started == 0 {
		t.Errorf("AC4: the owner is asked %d times and may start %d queues", asked, started)
	}
}
