package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	request = `name = "request"
start = "sort"

[steps.sort]
agent = "planner"
skill = "sort"
raises = { workflows = ["chore"], most = 3 }
pass = "processed"
fail = "refused"

[steps.processed]
stories = { done = ["done"], cancelled = "dropped" }
pass = "closed"

[steps.closed]
end = true

[steps.dropped]
end = true

[steps.refused]
park = true

[[route]]
from = ["refused"]
to = "sort"
`
	chore = `name = "chore"
start = "shape"

[steps.shape]
gates = ["story-shape"]
pass = "todo"

[steps.todo]

[steps.done]
end = true

[steps.cancelled]
end = true

[[route]]
from = ["todo"]
to = "done"

[[route]]
from = ["todo"]
to = "cancelled"
`
	twoRules = "[[workflows.rule]]\ncategory = \"request\"\nworkflow = \"request\"\n\n[[workflows.rule]]\ncategory = \"chore\"\nworkflow = \"chore\"\n\n[depends]"
)

func requests(t *testing.T, changes ...string) *Set {
	t.Helper()
	dir := edited(t, "factory.toml", "[depends]", twoRules)
	texts := map[string]string{"request.toml": request, "chore.toml": chore}
	for i := 0; i < len(changes); i += 3 {
		name := changes[i]
		if texts[name] == "" {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			texts[name] = string(data)
		}
		if !strings.Contains(texts[name], changes[i+1]) {
			t.Fatalf("%s does not contain %q", name, changes[i+1])
		}
		texts[name] = strings.Replace(texts[name], changes[i+1], changes[i+2], 1)
	}
	for name, text := range texts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set := loaded(t, dir)
	set.Repositories = []string{"child", "site"}
	return set
}

func (w *world) sorts(does func(item string) *Given) {
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		if a.Skill != "sort" {
			return w.agent(ctx, a)
		}
		return Report{Verdict: Passed, Session: fmt.Sprintf("sort-%s-%d", a.Item, a.Attempt), Family: "first", Stories: does(a.Item)}
	})
}

func (w *world) gives(stories ...NewStory) *Given {
	g := &Given{New: stories}
	for _, s := range stories {
		w.write(s.ID, "story.txt", s.Title)
	}
	return g
}

func aChore(id, repository string) NewStory {
	return NewStory{ID: id, Created: Created{Title: "chore " + id, Category: "chore", Repository: repository}}
}

func (w *world) asked(id string) {
	w.t.Helper()
	w.create(id, Created{Title: id, Category: "request"})
}

func TestAStepRaisesAllOfItsStoriesOrNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t))
	w.sorts(func(string) *Given { return w.gives(aChore("sto_1", "child"), aChore("sto_2", "site")) })
	w.asked("req_1")
	w.settle()
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": "site"} {
		it := w.item(id)
		if it.Step != "todo" || it.Repository != repository || it.Raised.Item != "req_1" || !slices.Equal(it.From, []string{"req_1"}) || it.Results["story-shape#0"].Verdict != Passed {
			t.Errorf("%s was not raised as a story is: %+v", id, it)
		}
	}
	if it := w.item("req_1"); it.Step != "processed" || !slices.Equal(it.Stories, []string{"sto_1", "sto_2"}) {
		t.Errorf("the item is at %s with %v", it.Step, it.Stories)
	}

	good := aChore("sto_1", "child")
	with := func(change func(*NewStory)) *Given {
		s := aChore("sto_2", "site")
		change(&s)
		return &Given{New: []NewStory{good, s}}
	}
	for name, c := range map[string]struct {
		given   *Given
		changes []string
		want    string
	}{
		"no title":              {with(func(s *NewStory) { s.Title = "" }), nil, `story 2, "", cannot be raised: title is missing`},
		"a strange repository":  {with(func(s *NewStory) { s.Repository = "moon" }), nil, `story 2, "chore sto_2", cannot be raised: repository "moon" is not in satelle.toml`},
		"another workflow":      {with(func(s *NewStory) { s.Category = "" }), nil, "it comes to workflow delivery, and this step raises only for chore"},
		"an ID that is taken":   {with(func(s *NewStory) { s.ID = "sto_open" }), nil, `"sto_open" is not one`},
		"an ID that is twice":   {with(func(s *NewStory) { s.ID = "sto_1" }), nil, "its ID sto_1 is given twice"},
		"more than the most":    {&Given{New: []NewStory{good, aChore("sto_2", ""), aChore("sto_3", "")}, Open: []string{"sto_open"}}, nil, "req_1 would have 4 stories, and the most is 3"},
		"room for one of two":   {with(func(*NewStory) {}), []string{"factory.toml", "[depends]", "[waiting]\nmin = 2\nmax = 2\nlast = \"1d\"\nwindow = \"1d\"\n\n[depends]"}, `story 2, "chore sto_2", cannot be raised: no new story is taken: waiting to start: 2, limit: 2`},
		"one that is not there": {&Given{New: []NewStory{good}, Open: []string{"sto_none"}}, nil, `story "sto_none" cannot be joined: there is no such story`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, requests(t, c.changes...))
			w.sorts(func(string) *Given { return c.given })
			w.create("sto_open", Created{Title: "open", Category: "chore"})
			w.settle()
			w.asked("req_1")
			w.settle()
			it := w.item("req_1")
			if it.Step != "refused" || !strings.Contains(it.Last.Reason, c.want) || len(it.Stories) != 0 {
				t.Errorf("it is at %s with %v: %q, want %q", it.Step, it.Stories, it.Last.Reason, c.want)
			}
			if _, state := w.fold(); !slices.Equal(state.Order, []string{"sto_open", "req_1"}) || len(state.Items["sto_open"].From) != 0 {
				t.Errorf("something was raised or joined: %v", state.Order)
			}
		})
	}
}

func TestStoriesOfAStepThatMayNotRaiseOrDidNotPassAreNotRaised(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t))
	w.reports["plan"] = []Report{{Verdict: Passed, Stories: &Given{New: []NewStory{aChore("sto_2", "")}}},
		{Verdict: Failed, Reason: "too vague", Stories: &Given{New: []NewStory{aChore("sto_2", "")}}}, {Verdict: Cannot, Reason: "enough"}}
	w.create("sto_1", Created{Title: "one"})
	w.until("sto_1", "blocked")
	moves := w.moves("sto_1")
	for i, want := range []string{"it gave stories, and step plan has no raises", "too vague; the stories that it gave are ignored, because it did not pass"} {
		if got := moves[i+1]; got.Cause != CauseFail || got.Reason != want {
			t.Errorf("move %d is by %s: %q, want %q", i+1, got.Cause, got.Reason, want)
		}
	}
	if _, state := w.fold(); len(state.Order) != 1 {
		t.Errorf("there are %v", state.Order)
	}
}

func TestAnOpenStoryIsJoinedAndNotRaisedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t))
	joins := map[string][]string{"req_1": {"sto_1", "sto_1", "req_2"}, "req_2": {"req_1"}, "req_3": {"sto_1"}, "req_4": {"sto_ended"}, "req_5": {"req_5"}}
	w.sorts(func(item string) *Given { return &Given{Open: joins[item]} })
	for _, id := range []string{"sto_1", "sto_ended"} {
		w.create(id, Created{Title: id, Category: "chore"})
	}
	w.settle()
	w.must(w.book.Move("sto_ended", "done", "", "it is there", owner))
	w.asked("req_2")
	w.pause("req_2")
	for _, id := range []string{"req_1", "req_3", "req_4", "req_5"} {
		w.asked(id)
		w.settle()
	}
	w.unpause("req_2")
	w.settle()
	if it := w.item("req_1"); it.Step != "processed" || !slices.Equal(it.Stories, []string{"sto_1", "req_2"}) {
		t.Errorf("req_1 is at %s with %v", it.Step, it.Stories)
	}
	if it := w.item("sto_1"); !slices.Equal(it.From, []string{"req_1", "req_3"}) || it.Raised.Item != "" {
		t.Errorf("sto_1 is from %v, raised by %+v", it.From, it.Raised)
	}
	for id, want := range map[string]string{
		"req_2": "req_2 is one of its own stories, and each would wait for the other",
		"req_4": "it has ended at done",
		"req_5": "it is the item itself",
	} {
		if it := w.item(id); it.Step != "refused" || !strings.HasSuffix(it.Last.Reason, want) || len(it.Stories) != 0 {
			t.Errorf("%s is at %s with %v: %q, want %q", id, it.Step, it.Stories, it.Last.Reason, want)
		}
	}
	if _, state := w.fold(); len(state.Order) != 7 {
		t.Errorf("there are %v", state.Order)
	}
}

func TestStoriesAreRaisedOnceWhereverTheLoopIsKilled(t *testing.T) {
	t.Parallel()
	begin := func(t *testing.T, races int) (w *world, sorts func()) {
		w = newWorld(t, requests(t))
		w.create("sto_open", Created{Title: "open", Category: "chore"})
		w.asked("req_1")
		n := 0
		sorts = func() {
			w.sorts(func(string) *Given {
				n++
				g := w.gives(aChore(fmt.Sprintf("sto_a%d", n), "child"), aChore(fmt.Sprintf("sto_b%d", n), "site"))
				g.New[0].Title, g.New[1].Title, g.Open = "a", "b", []string{"sto_open"}
				return g
			})
		}
		sorts()
		w.store.races = races
		return w, sorts
	}
	settles := func(w *world) error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return w.loop.Settle(ctx)
	}
	once := func(t *testing.T, w *world) {
		t.Helper()
		_, state := w.fold()
		var titles, raised []string
		for _, id := range state.Order {
			it := state.Items[id]
			titles = append(titles, it.Title)
			if it.Raised.Item != "" {
				raised = append(raised, id)
			}
			if id != "req_1" && (!slices.Equal(it.From, []string{"req_1"}) || it.Step != "todo") {
				t.Errorf("%s is at %s, from %v", id, it.Step, it.From)
			}
		}
		if it := state.Items["req_1"]; !slices.Equal(titles, []string{"open", "req_1", "a", "b"}) || !slices.Equal(it.Stories, append(raised, "sto_open")) && !slices.Equal(it.Stories, append([]string{"sto_open"}, raised...)) || it.Step != "processed" {
			t.Errorf("there are %v, and the item is at %s with %v", titles, it.Step, it.Stories)
		}
	}
	whole, _ := begin(t, 0)
	first := len(whole.store.events)
	whole.must(settles(whole))
	once(t, whole)
	last := len(whole.store.events)
	if last-first < 8 {
		t.Fatalf("only %d events to be killed after", last-first)
	}
	for at := first; at < last; at++ {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			t.Parallel()
			w, sorts := begin(t, 0)
			w.store.dies = at
			if err := settles(w); !errors.Is(err, errKilled) {
				t.Fatalf("it was not killed: %v", err)
			}
			w.store.dies = 0
			w.open("host-1")
			sorts()
			w.must(settles(w))
			once(t, w)
		})
	}
	for _, races := range []int{2, 3, 5} {
		t.Run(fmt.Sprintf("another writes before every append %d", races), func(t *testing.T) {
			t.Parallel()
			w, _ := begin(t, races)
			w.must(settles(w))
			once(t, w)
		})
	}
}

func TestAnItemGoesOnWhenItsStoriesHaveEnded(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ends []string
		went string
		why  string
	}{
		"one is done":   {[]string{"done", "cancelled"}, "sort pass processed pass closed", "its stories have ended: sto_1 at done, sto_2 at cancelled"},
		"none is done":  {[]string{"cancelled", "cancelled"}, "sort pass processed none dropped", "its stories have ended: sto_1 at cancelled, sto_2 at cancelled"},
		"there is none": {nil, "sort pass processed none dropped", "it has no stories"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, requests(t))
			w.sorts(func(string) *Given {
				if len(c.ends) == 0 {
					return nil
				}
				return w.gives(aChore("sto_1", "child"), aChore("sto_2", "site"))
			})
			w.asked("req_1")
			w.settle()
			if len(c.ends) != 0 {
				const both = "waits for its stories: sto_1 at todo, sto_2 at todo"
				w.waits("req_1", both)
				applied, state := w.fold()
				if got := Awaits(applied, state, w.now(), "req_1"); got != "req_1 is at processed and "+both {
					t.Errorf("it is said to await %q", got)
				}
				w.must(w.book.Move("sto_1", c.ends[0], "", "so be it", owner))
				w.pause("sto_2")
				w.settle()
				w.waits("req_1", "waits for its stories: sto_2 at todo")
				w.unpause("sto_2")
				w.must(w.book.Move("sto_2", c.ends[1], "", "so be it", owner))
				w.settle()
			}
			w.went("req_1", c.went)
			if got := w.item("req_1").Last.Reason; got != c.why {
				t.Errorf("it went on because %q, want %q", got, c.why)
			}
			if _, state := w.fold(); state.Finished[""] != strings.Count(c.went, "closed") {
				t.Errorf("%d are counted as finished", state.Finished[""])
			}
		})
	}
}

func TestAnItemAwaitsItsStoriesOnlyWhileOneOfThemIsOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t))
	w.sorts(func(item string) *Given {
		if item != "req_1" {
			return nil
		}
		return w.gives(aChore("sto_1", "child"), aChore("sto_2", "site"))
	})
	awaits := func(when, id string, want bool) {
		t.Helper()
		applied, state := w.fold()
		if got := AwaitsStories(applied, state, id); got != want {
			t.Errorf("%s %s at %s awaits its stories: %t", when, id, w.item(id).Step, got)
		}
	}
	w.asked("req_1")
	awaits("before it has a story", "req_1", false)
	w.settle()
	awaits("with two open stories", "req_1", true)
	awaits("a story without stories,", "sto_1", false)
	applied, state := w.fold()
	if state.Items["req_1"].Step = "sort"; AwaitsStories(applied, state, "req_1") {
		t.Error("it awaits its stories at a step that does not wait for them")
	}
	w.must(w.book.Move("sto_1", "done", "", "so be it", owner))
	awaits("with one open story", "req_1", true)
	w.must(w.book.Move("sto_2", "cancelled", "", "so be it", owner))
	awaits("with no open story", "req_1", false)
	w.settle()
	awaits("once it ended", "req_1", false)
}
