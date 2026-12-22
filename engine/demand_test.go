package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func waits(t *testing.T, stories int, kind Kind, changes ...string) (*world, Action) {
	t.Helper()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"}[:stories] {
		w.create(id, Created{})
	}
	w.settle()
	_, err := w.book.Apply(loaded(t, edited(t, changes...)), owner)
	w.must(err)
	return w, w.queued(kind)
}

func (w *world) queued(kind Kind) Action {
	w.t.Helper()
	all, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(all, func(a Action) bool { return a.Item == "" })
	if i < 0 || all[i].Kind != kind {
		w.t.Fatalf("the queue is not due as %s: %+v", kind, all)
	}
	a := all[i]
	a.Item, _ = w.newID()
	return a
}

func (w *world) tasks() (ids []string) {
	_, state := w.fold()
	for _, id := range state.Order {
		if state.Items[id].Queue != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestAC1AnAutoQueueIsStartedOnDemandWithWhatWaitsUpToMax(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stories, carries int
		kind             Kind
		changes          []string
	}{
		"min is not reached":  {2, 2, KindEarly, []string{"factory.toml", "min = 1", "min = 3"}},
		"wait is not reached": {3, 3, KindEarly, []string{"factory.toml", "min = 1", "min = 2"}},
		"more than max wait":  {3, 2, KindTask, []string{"factory.toml", "max = 5", "max = 2"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, a := waits(t, c.stories, c.kind, c.changes...)
			w.must(w.book.Start(a, bystander))
			if got := len(w.item(a.Item).Carries); got != c.carries {
				t.Fatalf("it carries %d and not %d", got, c.carries)
			}
			w.settle()
			if got := w.item("sto_1").Step; got != "done" {
				t.Fatalf("the story is at %s", got)
			}
		})
	}
}

func TestAC1AnAutoQueueThatNobodyStartsStillGoesByItsOwnRule(t *testing.T) {
	t.Parallel()
	w, _ := waits(t, 1, KindEarly, "factory.toml", "max = 5", "max = 4")
	w.settle()
	if got := w.tasks(); len(got) != 0 {
		t.Fatalf("it started before its wait was over: %v", got)
	}
	w.pass(15 * time.Minute)
	w.settle()
	if got := w.tasks(); len(got) != 1 {
		t.Fatalf("these tasks were started: %v", got)
	}
}

func TestAC2AtOnceHoldsForAStartOnDemand(t *testing.T) {
	t.Parallel()
	w, a := waits(t, 1, KindEarly, "factory.toml", "max = 5", "max = 4")
	w.exits("merge-candidate", 75)
	w.must(w.book.Start(a, owner))
	w.create("sto_2", Created{})
	w.settle()
	w.refused(w.book.Start(w.queued(KindWait), owner), "queue release cannot be started now: queue release holds 1 and has 1 of 1 tasks open")
}

func TestAC3ByNamesThePeopleAndRolesThatMayStartAQueueOnDemand(t *testing.T) {
	t.Parallel()
	w, a := waits(t, 1, KindEarly, "factory.toml", `start = "auto"`, "start = \"auto\"\nby = [\"orchestrator\", \"bo\"]")
	w.refused(w.book.Start(a, owner), "queue release is started on demand by orchestrator or bo, and ann is not one")
	w.must(w.book.Start(a, orchestrator))
	w, a = waits(t, 1, KindEarly, "factory.toml", `start = "auto"`, "start = \"auto\"\nby = [\"orchestrator\", \"bo\"]")
	w.must(w.book.Start(a, bystander))
	w, _ = waits(t, 1, KindEarly, "factory.toml", `start = "auto"`, "start = \"auto\"\nby = [\"orchestrator\"]")
	w.pass(15 * time.Minute)
	w.settle()
	if got := w.item("sto_1").Step; got != "done" {
		t.Fatalf("by also held back its own rule: the story is at %s", got)
	}
}

func TestAC4TheLedgerSaysWhoStartedATaskAndThatItWasOnDemand(t *testing.T) {
	t.Parallel()
	started := func(w *world, id string) (ledger.Event, string) {
		i := slices.IndexFunc(w.store.events, func(e ledger.Event) bool { return e.Subject == id && e.Operation == OpCreated })
		var reason string
		w.must(with(w.store.events[i], func(c Created) { reason = c.Reason }))
		return w.store.events[i], reason
	}
	w, a := waits(t, 1, KindEarly, "factory.toml", "min = 1", "min = 3")
	w.must(w.book.Start(a, bystander))
	if e, reason := started(w, a.Item); e.Actor != "bo" || e.ActorKind != ledger.KindPerson || reason != "queue release holds 1 and starts with 3, and bo started it on demand" {
		t.Fatalf("%s started it: %s", e.Actor, reason)
	}
	w, _ = waits(t, 1, KindEarly, "factory.toml", "max = 5", "max = 4")
	w.pass(15 * time.Minute)
	w.settle()
	if e, reason := started(w, w.tasks()[0]); e.Actor != "satelle" || strings.Contains(reason, "on demand") {
		t.Fatalf("%s started it: %s", e.Actor, reason)
	}
}

func TestAC6TwoStartsAtTheSameMomentMakeOneTask(t *testing.T) {
	t.Parallel()
	for kind, changes := range map[Kind][]string{
		KindEarly: {"factory.toml", "at_once = 1", "", "factory.toml", "min = 1", "min = 4"},
		KindTask:  {"factory.toml", "at_once = 1", "", "factory.toml", "max = 5", "max = 1"},
	} {
		w, first := waits(t, 3, kind, changes...)
		second := w.queued(kind)
		w.must(w.book.Start(first, owner))
		w.refused(w.another("host-2").Book.Start(second, bystander), "queue release has changed since this task was due")
		if got := w.tasks(); !slices.Equal(got, []string{first.Item}) {
			t.Fatalf("these tasks were made: %v", got)
		}
	}
}
