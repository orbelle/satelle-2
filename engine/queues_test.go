package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func queueing(t *testing.T, changes ...string) *world {
	t.Helper()
	var all []string
	for i := 0; i < len(changes); i += 2 {
		all = append(all, "factory.toml", changes[i], changes[i+1])
	}
	return newWorld(t, loaded(t, edited(t, all...)))
}

func (w *world) approved(id, repository string) {
	w.t.Helper()
	w.create(id, Created{Repository: repository})
	w.settle()
	w.at(id, "approved")
	w.pass(time.Minute)
}

func (w *world) beganWith(task string) string {
	w.t.Helper()
	var carried []string
	for _, e := range w.store.events {
		if e.Subject == task && e.Operation == OpCreated {
			w.must(with(e, func(c Created) {
				for _, story := range c.Carries {
					carried = append(carried, story.Item)
				}
			}))
		}
	}
	return strings.Join(carried, " ")
}

func (w *world) began(want ...string) {
	w.t.Helper()
	var got []string
	for _, id := range w.tasks() {
		got = append(got, w.beganWith(id))
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("the tasks carry %q and not %q", got, want)
	}
}

func TestWaitingStoriesOfTwoRepositoriesGoIntoATaskForEach(t *testing.T) {
	t.Parallel()
	w := queueing(t)
	stories := []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_5"}
	for i, repository := range []string{"child", "site", "child", "site", ""} {
		w.approved(stories[i], repository)
	}
	w.pass(time.Hour)
	w.settle()
	w.began("sto_1 sto_3", "sto_2 sto_4", "sto_5")
	for i, repository := range []string{"child", "site", ""} {
		if it := w.item(w.tasks()[i]); it.Repository != repository || it.Step != "done" {
			t.Errorf("%s is for repository %q and at %s", it.ID, it.Repository, it.Step)
		}
	}
	for _, id := range stories {
		w.at(id, "done")
	}
}

func TestMinMaxAndWaitOfAQueueCountForEachRepository(t *testing.T) {
	t.Parallel()
	t.Run("min", func(t *testing.T) {
		t.Parallel()
		w := queueing(t, "min = 1", "min = 2")
		w.approved("sto_1", "site")
		w.approved("sto_2", "child")
		w.pass(time.Hour)
		w.settle()
		w.began()
		if a := w.queued(KindEarly); a.Reason != "queue release holds 1 of repository site and starts with 2; 1 more of another repository or branch wait for a task of their own" {
			t.Fatal(a.Reason)
		}
		w.create("sto_3", Created{Repository: "child"})
		w.settle()
		w.began("sto_2 sto_3")
		w.at("sto_1", "approved")
	})
	t.Run("max", func(t *testing.T) {
		t.Parallel()
		w := queueing(t, "max = 5", "max = 2")
		w.approved("sto_1", "site")
		w.approved("sto_2", "child")
		w.began()
		w.create("sto_3", Created{Repository: "child"})
		w.settle()
		w.began("sto_2 sto_3")
		w.approved("sto_4", "child")
		w.pass(time.Hour)
		w.settle()
		w.began("sto_2 sto_3", "sto_1", "sto_4")
	})
	t.Run("wait", func(t *testing.T) {
		t.Parallel()
		w := queueing(t)
		w.approved("sto_1", "child")
		w.pass(9 * time.Minute)
		w.approved("sto_2", "site")
		w.pass(4 * time.Minute)
		w.settle()
		w.began("sto_1")
		w.at("sto_2", "approved")
		w.pass(10 * time.Minute)
		w.settle()
		w.began("sto_1", "sto_2")
	})
}

func TestARepositoryGetsItsTurnWhileAnotherKeepsFillingTheQueue(t *testing.T) {
	t.Parallel()
	t.Run("one task at once", func(t *testing.T) {
		t.Parallel()
		w := queueing(t, `wait = "15m"`, "", "max = 5", "max = 1")
		w.exits("merge-candidate", 75)
		w.create("sto_1", Created{Repository: "child"})
		w.settle()
		held := w.tasks()[0]
		w.at(held, "blocked")
		w.approved("sto_2", "child")
		w.approved("sto_3", "site")
		w.approved("sto_4", "child")
		w.began("sto_1")
		w.must(w.book.Move(held, Prior, "", "it can go on", owner))
		w.settle()
		w.began("sto_1", "sto_2", "sto_3", "sto_4")
		open := 0
		for _, e := range w.store.events {
			if !slices.Contains(w.tasks(), e.Subject) {
				continue
			}
			switch {
			case e.Operation == OpCreated:
				open++
			case e.Operation == OpMoved:
				w.must(with(e, func(a Action) {
					if a.To == "done" {
						open--
					}
				}))
			}
			if open > 1 {
				t.Fatalf("%d tasks were open at event %d", open, e.Sequence)
			}
		}
	})
	t.Run("two tasks at once", func(t *testing.T) {
		t.Parallel()
		w := queueing(t, "at_once = 1", "at_once = 2")
		w.exits("merge-candidate", 75, 75)
		w.approved("sto_1", "child")
		w.approved("sto_2", "site")
		w.pass(time.Hour)
		w.settle()
		w.began("sto_1", "sto_2")
		w.approved("sto_3", "yard")
		w.pass(time.Hour)
		w.settle()
		w.began("sto_1", "sto_2")
		if a := w.queued(KindWait); a.Reason != "queue release holds 1 and has 2 of 2 tasks open" {
			t.Fatal(a.Reason)
		}
	})
}

type refusing struct {
	*world
	item string
}

func (r refusing) Revision(ctx context.Context, id string) (Revision, error) {
	if id == r.item {
		return Revision{}, refuse("%s works in more than one repository", id)
	}
	return r.world.Revision(ctx, id)
}

func TestATaskOfSeveralRepositoriesThatHasNotBegunEndsAndItsStoriesWaitAgain(t *testing.T) {
	t.Parallel()
	const task = "tsk_old"
	type past struct {
		op, step string
		payload  any
	}
	start := Action{Kind: KindCommand, Workflow: "release", Step: "merge", Visit: 1, Attempt: 1, Command: "merge-candidate"}
	for name, c := range map[string]struct {
		past []past
		ends bool
	}{
		"never started": {nil, true},
		"stopped before it had a worktree": {[]past{
			{OpStarted, "merge", start},
			{OpFinished, "merge", start.Answer(Cannot, "it has no worktree")},
			{OpMoved, "merge", Action{Kind: KindMove, Step: "merge", To: "blocked", Cause: CauseStuck, Reason: "it has no worktree"}},
		}, true},
		"begun": {[]past{{OpRevised, "merge", Revision{ID: "abc"}}, {OpStarted, "merge", start}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := queueing(t, `start = "auto"`, `start = "person"`)
			w.approved("sto_1", "child")
			w.approved("sto_2", "site")
			applied, _ := w.fold()
			made := Created{Workflow: "release", Version: applied.Current, Queue: "release", Carries: []Carried{{Item: "sto_1"}, {Item: "sto_2"}}}
			for _, p := range append([]past{{OpCreated, "merge", made}}, c.past...) {
				if a, ok := p.payload.(Action); ok {
					a.Version, a.Onto = applied.Current, applied.Current
					p.payload = a
				}
				text, err := json.Marshal(p.payload)
				w.must(err)
				w.store.events = ledger.Append(w.store.events, ledger.Event{At: w.now().Format(time.RFC3339Nano), Actor: satelle.Name, ActorKind: satelle.Kind,
					Subject: task, Station: p.step, Operation: p.op, Evidence: string(text)})
			}
			if !c.ends {
				if due := w.due(KindEnd, task); len(due) != 0 || len(w.item(task).Carries) != 2 {
					t.Fatalf("%+v is due, and it carries %v", due, w.item(task).Carries)
				}
				return
			}
			w.loop.Revisions = refusing{w, task}
			w.settle()
			if it := w.item(task); !it.Ended || len(it.Carries) != 0 {
				t.Fatalf("it has not ended and carries %v\n%s", it.Carries, w.history(task))
			}
			if by, a := w.last(task, OpEnded); by != satelle.Name || a.Reason != "it carries stories of 2 repositories (child, site), and a task works in one" {
				t.Errorf("%s ended it: %s", by, a.Reason)
			}
			for _, id := range []string{"sto_1", "sto_2"} {
				w.at(id, "approved")
				if it := w.item(id); it.Task != "" {
					t.Errorf("%s is still carried by %s", id, it.Task)
				}
			}
			if a := w.queued(KindOffer); len(a.Carries) != 1 || a.Carries[0].Item != "sto_1" {
				t.Errorf("the queue offers %v", a.Carries)
			}
		})
	}
}

func TestATaskHasThePlaceOfTheStoryItCarries(t *testing.T) {
	t.Parallel()
	w := queueing(t, "at_once = 1", "at_once = 2")
	w.approved("sto_1", "child")
	w.approved("sto_2", "site")
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, false })
	w.pass(time.Hour)
	w.settle()
	w.began("sto_1", "sto_2")
	tasks := w.tasks()
	due := func() (ids []string) {
		all, err := w.book.Due()
		w.must(err)
		for _, a := range all {
			if a.Works() {
				ids = append(ids, a.Item)
			}
		}
		return slices.Compact(ids)
	}
	if got := due(); !slices.Equal(got, tasks) {
		t.Fatalf("without an order %v is due", got)
	}
	w.refused(w.book.Order(tasks[1:], orchestrator), tasks[1]+" is a task: name a story that it carries, and the task has the place of that story")
	w.must(w.book.Order([]string{"sto_2", "sto_1"}, orchestrator))
	if got := due(); !slices.Equal(got, []string{tasks[1], tasks[0]}) {
		t.Errorf("with the story of the second first in the order %v is due", got)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.refused(w.book.Order(tasks[:1], orchestrator), tasks[0]+" is a task that carries no story, and only stories are put in order: leave it out")
}

func (w *world) takesNext(queue string, kind Kind, want string) Action {
	w.t.Helper()
	all, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(all, func(a Action) bool { return a.Item == "" && a.Queue == queue })
	if i < 0 {
		w.t.Fatalf("queue %s is not due: %+v", queue, all)
	}
	var carries []string
	for _, c := range all[i].Carries {
		carries = append(carries, c.Item)
	}
	if got := strings.Join(carries, " "); got != want || all[i].Kind != kind {
		w.t.Fatalf("queue %s is due as %s with %q, and not as %s with %q", queue, all[i].Kind, got, kind, want)
	}
	a := all[i]
	a.Item, _ = w.newID()
	return a
}

func (w *world) orders(ids ...string) {
	w.t.Helper()
	w.must(w.book.Order(ids, orchestrator))
}

func TestAQueueTakesTheStoriesInTheOrderFirstAndThenThoseThatWaitLongest(t *testing.T) {
	t.Parallel()
	for most, want := range map[int][2]string{
		3: {"sto_2 sto_4 sto_1", "sto_3 sto_1 sto_2"},
		5: {"sto_2 sto_4 sto_1 sto_3", "sto_3 sto_1 sto_2 sto_4"},
	} {
		w := newWorld(t, poems(t, onQueue(func(q *Queue) { q.Max = most })))
		for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
			w.poem(id, "")
		}
		for _, id := range []string{"sto_2", "sto_4", "sto_1", "sto_3"} {
			w.pass(time.Minute)
			w.goes(id, "line")
		}
		w.takesNext("press", KindTask, want[0])
		w.orders("sto_3", "sto_1")
		w.must(w.book.Start(w.takesNext("press", KindTask, want[1]), satelle))
		w.began(want[1])
	}
}

func TestATaskThatWaitsInAQueueHasThePlaceOfTheStoryItCarries(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, func(s *Set) {
		onQueue(func(q *Queue) { q.Max, q.AtOnce = 1, 2 })(s)
		s.Workflows["print"].Steps["set"] = Step{Queue: "bindery", Pass: "out"}
		s.Workflows["bind"] = Workflow{Name: "bind", Start: "sew", Steps: map[string]Step{"sew": {Command: "vet", Pass: "out"}, "out": {End: true, Carried: "pass"}}}
		s.Queues["bindery"] = Queue{Workflow: "bind", Start: "auto", Min: 1, Max: 1, AtOnce: 1}
	}))
	var tasks []string
	for _, id := range []string{"sto_1", "sto_2"} {
		w.pass(time.Minute)
		w.poem(id, "line")
		a := w.takesNext("press", KindTask, id)
		w.must(w.book.Start(a, satelle))
		tasks = append(tasks, a.Item)
	}
	w.takesNext("bindery", KindTask, tasks[0])
	w.orders("sto_2")
	w.takesNext("bindery", KindTask, tasks[1])
}

func TestTheRepositoryWithTheFirstStoryInTheOrderThatIsReadyGetsTheNextTask(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, onQueue(func(q *Queue) { q.Min = 2 })))
	for i, repository := range []string{"child", "child", "site", "site", "yard"} {
		id := "sto_" + string(rune('1'+i))
		w.pass(time.Minute)
		w.create(id, Created{Title: id, Repository: repository, Revision: Revision{ID: "r1"}})
		w.goes(id, "line")
	}
	w.takesNext("press", KindTask, "sto_1 sto_2")
	w.orders("sto_5", "sto_4", "sto_2")
	w.takesNext("press", KindTask, "sto_4 sto_3")
}

func TestTheOrderStartsNoTaskEarlyAndTheWaitCountsFromTheStoryThatWaitedLongest(t *testing.T) {
	t.Parallel()
	w := newWorld(t, poems(t, onQueue(func(q *Queue) { q.Min, q.Wait = 2, Duration(time.Hour) })))
	w.poem("sto_1", "line")
	ready := w.now().Add(time.Hour)
	w.orders("sto_1")
	w.pass(50 * time.Minute)
	w.takesNext("press", KindEarly, "sto_1")
	w.poem("sto_2", "line")
	w.orders("sto_2")
	w.takesNext("press", KindEarly, "sto_2 sto_1")
	for _, id := range []string{"sto_1", "sto_2"} {
		if s := w.progress().Of(id); s.By != ByTime || !s.Until.Equal(ready) {
			t.Errorf("%s is moved by %+v, and not by the time %s", id, *s, ready)
		}
	}
	w.pass(10 * time.Minute)
	task := w.takesNext("press", KindTask, "sto_2 sto_1")
	w.must(w.book.Start(task, satelle))
	w.poem("sto_3", "line")
	w.orders("sto_3")
	w.takesNext("press", KindWait, "sto_3")
	if c := w.item(task.Item).Carries; len(c) != 2 || c[0].Item != "sto_2" || c[1].Item != "sto_1" {
		t.Errorf("the task that was there carries %v", c)
	}
}
