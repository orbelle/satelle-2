package engine

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func (w *world) sung(id string) {
	w.t.Helper()
	w.must(w.book.Create(id, Created{Tags: []string{"old"}, Revision: Revision{ID: id}}, owner))
	for !w.item(id).Ended {
		due, err := w.book.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a Action) bool {
			return a.Item == id && (a.begins() || a.Kind == KindSkip || a.Kind == KindMove)
		})
		if i < 0 {
			w.t.Fatalf("nothing of %s is due: %+v", id, due)
		}
		w.must(w.book.Do(due[i], satelle, "host-1"))
		if due[i].begins() {
			w.end(due[i], Passed)
		}
	}
}

func untagged(it Item) Item {
	it.Tags, it.Tagged = nil, 0
	return it
}

func TestTagsChangeOnOpenAndEndedStoriesAndNothingElseDoes(t *testing.T) {
	t.Parallel()
	w := judged(t)
	w.sung("sto_2")
	w.must(w.book.Reword("sto_1", Created{Tags: []string{"old", "kept"}}, owner))
	w.end(w.begin("metre", 0), Passed)
	w.begin("pair", 0)
	ids := []string{"sto_1", "sto_2"}
	before := map[string]Item{}
	for _, id := range ids {
		before[id] = w.item(id)
	}
	standing := w.book.Standing("sto_1")
	due, err := w.book.Due()
	w.must(err)
	n := len(w.store.events)

	_, err = w.book.Tag([]string{"sto_1", "sto_9"}, []string{"epic:web"}, nil, orchestrator)
	w.refused(err, "there is no item sto_9")
	_, err = w.book.Tag([]string{"sto_1", "sto_1"}, []string{"epic:web"}, nil, orchestrator)
	w.refused(err, "sto_1 is named twice")
	if len(w.store.events) != n {
		t.Fatal("a call that is refused changed a story")
	}
	changed, err := w.book.Tag(ids, []string{"epic:web", "epic:web"}, []string{"old"}, orchestrator)
	w.must(err)
	if !slices.Equal(changed, ids) || len(w.store.events) != n+2 {
		t.Fatalf("it changed %v with %d events", changed, len(w.store.events)-n)
	}
	for i, id := range ids {
		if e := w.store.events[n+i]; e.Operation != OpTagged || e.Subject != id || e.Actor != orchestrator.Name || e.ActorKind != orchestrator.Kind {
			t.Errorf("the event is %+v", e)
		}
		now := w.item(id)
		if want := map[string][]string{"sto_1": {"kept", "epic:web"}, "sto_2": {"epic:web"}}[id]; !slices.Equal(now.Tags, want) {
			t.Errorf("%s has the tags %v, and not %v", id, now.Tags, want)
		}
		if !reflect.DeepEqual(untagged(now), untagged(before[id])) {
			t.Errorf("more than the tags of %s changed: from\n%+v\nto\n%+v", id, before[id], now)
		}
	}
	if now := w.book.Standing("sto_1"); !slices.Equal(now, standing) {
		t.Errorf("the gates stand as %+v, and before as %+v", now, standing)
	}
	if now, err := w.book.Due(); err != nil || !reflect.DeepEqual(now, due) {
		t.Errorf("due is %+v, and before %+v: %v", now, due, err)
	}
	if changed, err := w.book.Tag(ids, []string{"epic:web"}, []string{"old"}, orchestrator); err != nil || len(changed) != 0 || len(w.store.events) != n+2 {
		t.Errorf("the same again changed %v with %d events: %v", changed, len(w.store.events)-n-2, err)
	}
}

func TestATagThatTheProcessActsOnIsRefusedWithWhatNamesIt(t *testing.T) {
	t.Parallel()
	w := judged(t)
	w.sung("sto_2")
	_, err := w.book.Apply(&Set{
		Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
			"verse":  {Gates: [][]string{{"tune"}}, Pass: "chorus", Fail: "verse"},
			"chorus": {Gates: [][]string{{"wet"}}, Pass: "sung", Fail: "verse", When: When{Tag: "choir"}},
			"sung":   {End: true},
			"binned": {End: true},
		}, Routes: []Route{{From: []string{Any}, To: "binned", When: When{Tag: "bad"}}}}},
		Gates:   map[string]Gate{"tune": {Command: "hum"}, "wet": {Command: "soak", When: When{Tag: "storm"}}},
		Rules:   Rules{Default: "song", Rule: []Rule{{Tag: "ballad", Workflow: "song"}}},
		Depends: Depends{Tag: "after", MetBy: []string{"sung"}},
		Waiting: &Waiting{Min: 1, Max: 5, Last: Duration(time.Hour), Window: Duration(time.Hour), Tags: []string{"urgent"}},
	}, owner)
	w.must(err)
	for tag, names := range map[string]string{
		"after:sto_1": "depends",
		"ballad":      "workflows.rule",
		"urgent":      "waiting.tags",
		"choir":       "step chorus of workflow song",
		"bad":         "the route to binned of workflow song",
		"storm":       "gate wet",
	} {
		for _, id := range []string{"sto_1", "sto_2"} {
			_, err := w.book.Tag([]string{id}, []string{tag}, nil, orchestrator)
			w.refused(err, "because "+names+" names it: satelle story revise changes it")
			_, err = w.book.Tag([]string{id}, nil, []string{tag}, orchestrator)
			w.refused(err, "because "+names+" names it: satelle story revise changes it")
		}
	}
	_, err = w.book.Tag([]string{"sto_2", "sto_1"}, []string{"rain"}, nil, orchestrator)
	w.refused(err, "tag rain of sto_1 is not changed this way, because gate wet names it")
	for _, tag := range []string{"", "two words", "a\ttab"} {
		_, err = w.book.Tag([]string{"sto_1"}, []string{tag}, nil, orchestrator)
		w.refused(err, "is no tag to add")
	}
	_, err = w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, []string{"epic:web"}, orchestrator)
	w.refused(err, "tag epic:web is both added and removed")
	for id, tag := range map[string]string{"sto_1": "after", "sto_2": "rain"} {
		if changed, err := w.book.Tag([]string{id}, []string{tag}, nil, orchestrator); err != nil || !slices.Equal(changed, []string{id}) {
			t.Errorf("tag %s of %s, which nothing names: %v %v", tag, id, changed, err)
		}
	}
}

func TestOnlyAPersonOfTheFactoryOrTheOrchestratorTagsAStory(t *testing.T) {
	t.Parallel()
	w := judged(t)
	_, err := w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, bystander)
	w.refused(err, "bo is neither")
	_, err = w.book.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, orchestrator)
	w.must(err)
}
