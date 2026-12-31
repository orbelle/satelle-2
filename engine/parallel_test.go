package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type past struct {
	workflow string
	at       int
	hours    []float64
	cause    string
}

func (p past) into(state *State, ended time.Time) {
	for _, h := range p.hours {
		worked := time.Duration(h * float64(time.Hour))
		id := fmt.Sprintf("sto_%d", len(state.Items))
		it := &Item{ID: id, Workflow: p.workflow, Ended: true, Entered: ended, Last: Action{Cause: p.cause}, worked: worked, crowd: worked * time.Duration(p.at)}
		state.Items[id] = it
		state.ended(it, 0)
	}
}

func times(n int, hours float64) []float64 { return slices.Repeat([]float64{hours}, n) }

func TestTheHistoryAllowsOneLessThanTheLowestNumberThatIsTooMany(t *testing.T) {
	t.Parallel()
	began := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	p := Parallel{Limit: 6, History: Duration(24 * time.Hour), Least: 3, Raise: Duration(1000 * time.Hour), Waiting: 6}
	slowed := []past{{"small", 2, times(3, 2), CausePass}, {"small", 5, times(3, 6), CausePass}}
	for _, c := range []struct {
		name  string
		past  []past
		later time.Duration
		last  int
		want  int
	}{
		{"nothing has ended", nil, 0, 0, 6},
		{"too few worked with more", []past{{"small", 4, times(3, 4), CausePass}, {"small", 6, times(2, 9), CausePass}}, 0, 0, 6},
		{"too few worked with fewer", []past{{"small", 4, times(2, 4), CausePass}, {"small", 6, times(3, 9), CausePass}}, 0, 0, 6},
		{"more at once finished more", []past{{"small", 4, times(3, 4), CausePass}, {"small", 6, times(3, 5), CausePass}}, 0, 0, 6},
		{"more at once finished fewer", []past{{"small", 4, times(3, 4), CausePass}, {"small", 6, times(3, 8), CausePass}}, 0, 0, 4},
		{"the same is too many", []past{{"small", 3, times(3, 3), CausePass}, {"small", 5, times(3, 5), CausePass}}, 0, 0, 3},
		{"numbers above the lowest one do not matter", append([]past{{"small", 6, times(3, 6), CausePass}}, slowed...), 0, 0, 2},
		{"the smaller result of two workflows decides", append([]past{{"large", 3, times(3, 3), CausePass}, {"large", 4, times(3, 8), CausePass}}, slowed...), 0, 0, 2},
		{"a story that did not pass took for ever", []past{{"small", 2, times(3, 2), CausePass}, {"small", 5, times(1, 2), CausePass}, {"small", 5, times(2, 2), CauseFail}}, 0, 0, 2},
		{"it stays while the history says so", slowed, 23 * time.Hour, 2, 2},
		{"it rises at once when that is too old", slowed, 25 * time.Hour, 2, 6},
	} {
		state := State{Items: map[string]*Item{}}
		for _, past := range c.past {
			past.into(&state, began)
		}
		if c.last != 0 {
			state.Pace = Pace{Number: c.last, Limit: 6, History: c.last, By: ByHistory}.after(Pace{}, began)
		}
		now := began.Add(c.later)
		for range p.Limit {
			now = now.Add(time.Minute)
			state.Pace, _ = Applied{}.Pace(state, now, p, 9, "")
			now = now.Add(time.Minute)
			past{"other", 1, times(p.Least, 1), CausePass}.into(&state, now)
		}
		if state.Pace.History != c.want || state.Pace.Number != c.want {
			t.Errorf("%s: it rests at %+v and not at %d", c.name, state.Pace, c.want)
		}
	}
}

type factory struct {
	*world
	Parallel
	load  int
	made  int
	paces []Pace
}

func newFactory(t *testing.T, p Parallel) *factory {
	t.Helper()
	flow := func(name string) Workflow {
		return Workflow{Name: name, Start: "work", Steps: map[string]Step{"work": {Command: "it", Pass: "last"}, "last": {End: true}}}
	}
	return &factory{world: newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow("small"), "large": flow("large")}, Rules: Rules{Default: "small"}}), Parallel: p, load: p.Limit}
}

func (f *factory) asks() Pace {
	f.t.Helper()
	applied, state := f.fold()
	pace, changed := applied.Pace(state, f.now(), f.Parallel, f.load, "the machine is hot")
	if changed {
		f.must(f.book.Note(OpParallel, "", pace, satelle))
		f.paces = append(f.paces, pace)
	}
	return pace
}

func (f *factory) together(workflow string, n int, takes time.Duration) {
	f.t.Helper()
	var ids []string
	for range n {
		f.made++
		id := fmt.Sprintf("sto_%d", f.made)
		f.create(id, Created{Workflow: workflow, Revision: Revision{ID: "one"}})
		f.must(f.book.Do(f.due(KindCommand, id)[0], satelle, "host 1"))
		ids = append(ids, id)
	}
	f.pass(takes)
	for _, id := range ids {
		it := f.item(id)
		r := it.Open[""].Answer(Passed, "")
		r.After = &Revision{ID: "one"}
		f.must(f.book.Finish(r, satelle))
		f.must(f.book.Do(f.due(KindMove, id)[0], satelle, ""))
		f.asks()
	}
}

func (f *factory) slowed() {
	f.t.Helper()
	for range 3 {
		f.together("small", 1, 10*time.Minute)
	}
	f.together("small", 6, 5*time.Hour)
}

func TestStoriesOfDifferentWorkflowsAreNotCompared(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 6, History: Duration(7 * 24 * time.Hour), Least: 5, Raise: Duration(6 * time.Hour), Waiting: 6})
	for range 6 {
		f.together("small", 1, 10*time.Minute)
	}
	for range 3 {
		f.together("large", 6, 5*time.Hour)
	}
	if len(f.paces) != 1 || f.paces[0].Number != 6 {
		t.Errorf("stories that were as fast together as alone change the number: %+v", f.paces)
	}
}

func TestMoreThatFinishesFewerLowersTheNumberOneAtATime(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 6, History: Duration(7 * 24 * time.Hour), Least: 5, Raise: Duration(6 * time.Hour), Waiting: 6})
	takes := func(n int) time.Duration { return time.Duration(max(4, n*n)) * 150 * time.Second }
	for _, n := range []int{2, 3} {
		f.load = n
		for range 6 / n {
			f.together("small", n, takes(n))
		}
	}
	f.load = f.Limit
	for range 6 {
		n := f.asks().Number
		f.together("small", n, takes(n))
	}
	numbers := []int{f.Limit}
	for _, pace := range f.paces {
		if pace.History != numbers[len(numbers)-1] {
			numbers = append(numbers, pace.History)
		}
	}
	if !slices.Equal(numbers, []int{6, 5, 4, 3, 2}) {
		t.Errorf("the history allows one after the other %v: %+v", numbers, f.paces)
	}
}

func TestTheNumberIsLoweredAgainOnlyAfterEnoughStoriesEnded(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 6, History: Duration(7 * 24 * time.Hour), Least: 3, Raise: Duration(6 * time.Hour), Waiting: 6})
	f.slowed()
	f.pass(time.Minute)
	was := f.asks().History
	for _, c := range []struct {
		workflow string
		want     int
	}{{"small", was}, {"large", was}, {"large", was - 1}, {"large", was - 1}, {"small", was - 1}, {"large", was - 2}} {
		f.together(c.workflow, 1, 10*time.Minute)
		if got := f.asks().History; got != c.want {
			t.Fatalf("the history allows %d and not %d: %+v", got, c.want, f.paces)
		}
	}
}

func TestANumberThatTheHistoryHeldDownIsRaisedByOne(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 6, History: Duration(7 * 24 * time.Hour), Least: 3, Raise: Duration(6 * time.Hour), Waiting: 6})
	allows := func(want int, when string) {
		t.Helper()
		if got := f.asks().History; got != want {
			t.Fatalf("%s the history allows %d and not %d: %+v", when, got, want, f.paces)
		}
	}
	f.slowed()
	allows(5, "after the first lowering")
	for range f.Least {
		f.together("small", 1, 10*time.Minute)
	}
	allows(4, "after the second lowering")
	f.pass(2 * time.Hour)
	f.load = 2
	allows(4, "when the load begins to decide")
	f.pass(10 * time.Hour)
	allows(4, "after ten hours in which the load decided")
	f.load = f.Limit
	allows(4, "when the history decides again")
	for range f.Least - 1 {
		f.together("small", 1, time.Hour)
	}
	f.pass(2*time.Hour - time.Minute)
	allows(4, "just before six hours")
	f.together("small", 1, time.Minute)
	allows(5, "at six hours, with a lowering due as well,")
	for range f.Least - 1 {
		f.together("small", 1, 10*time.Minute)
	}
	allows(5, "before enough stories have ended since the raise")
	f.together("small", 1, 10*time.Minute)
	allows(4, "when enough stories have ended since the raise")
}

func TestTheReasonOfTheHistoryNamesTheWorkflowAndBothGroups(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 6, History: Duration(7 * 24 * time.Hour), Least: 3, Raise: Duration(6 * time.Hour), Waiting: 6})
	f.asks()
	f.slowed()
	for range f.Least {
		f.together("small", 1, 10*time.Minute)
	}
	f.load = 2
	f.asks()
	f.load = f.Limit
	f.asks()
	f.pass(6 * time.Hour)
	f.asks()
	const six = "by history: of workflow small, 6 stories with 2 or more at once finish 1.20 an hour and 6 with fewer finish 6.00"
	want := []string{
		"6 by limit: neither the load nor the history asks for fewer",
		"5 by history: of workflow small, 3 stories with 2 or more at once finish 1.20 an hour and 3 with fewer finish 6.00",
		"4 " + six,
		"2 by load: the machine is hot",
		"4 " + six,
		"5 " + six,
	}
	var got []string
	for _, pace := range f.paces {
		got = append(got, fmt.Sprintf("%d by %s: %s", pace.Number, pace.By, pace.Reason))
	}
	if !slices.Equal(got, want) {
		t.Errorf("the numbers and reasons are\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAC3AnItemThatGaveItsPlaceUpIsNotAtWork(t *testing.T) {
	t.Parallel()
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{
		"first": {Command: "it", Pass: "second"}, "second": {Command: "it", Gates: [][]string{{"look"}}, Pass: "last"}, "last": {End: true}}}
	w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"}, Gates: map[string]Gate{"look": {Command: "it"}}})
	at := Revision{ID: "one"}
	w.create("sto_1", Created{Revision: at})
	work := func() {
		t.Helper()
		due := w.due(KindCommand, "sto_1")[0]
		w.must(w.book.Do(due, satelle, "host 1"))
		w.pass(time.Hour)
		r := due.Answer(Passed, "")
		r.After = &at
		w.must(w.book.Finish(r, satelle))
	}
	work()
	w.must(w.book.Do(w.due(KindMove, "sto_1")[0], satelle, ""))
	work()
	w.pass(time.Hour)
	w.must(w.book.Note(OpLeft, "sto_1", Action{Reason: "a secret is missing"}, satelle))
	w.pass(time.Hour)
	w.must(w.book.Note(OpLeft, "sto_1", Action{Reason: "a secret is missing"}, satelle))
	if it := w.item("sto_1"); it.Place != "" || it.worked != 3*time.Hour || it.crowd != 3*time.Hour {
		t.Errorf("AC3: it has place %q and was at work for %s, among others for %s", it.Place, it.worked, it.crowd)
	}
	if applied, state := w.fold(); applied.Flow(state, w.now()) != (Flow{Parked: 1, Waiting: 1}) {
		t.Errorf("AC4: %+v", applied.Flow(state, w.now()))
	}
}

func TestAC4AnItemKeepsItsPlaceThroughItsStep(t *testing.T) {
	t.Parallel()
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{
		"first":  {Command: "it", Gates: [][]string{{"look"}, {"boss"}}, Pass: "second"},
		"second": {Command: "it", Gates: [][]string{{"outside"}}, Pass: "last"}, "last": {End: true}}}
	w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"},
		Gates: map[string]Gate{"look": {Command: "it"}, "boss": {Person: "ann"}, "outside": {Ask: "it", Answer: "it"}}})
	at := Revision{ID: "one"}
	place := func(id, want, when string) {
		t.Helper()
		if it := w.item(id); it.Place != want {
			t.Errorf("AC4: %s the place is %q and not %q", when, it.Place, want)
		}
	}
	begin := func(id string) Action {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		i := slices.IndexFunc(all, func(a Action) bool { return a.Item == id })
		w.must(w.book.Do(all[i], satelle, "host 2"))
		return all[i]
	}
	finish := func(a Action, by Actor) {
		t.Helper()
		r := a.Answer(Passed, "")
		if a.Gate == "" {
			r.After = &at
		}
		w.must(w.book.Finish(r, by))
	}
	w.create("sto_1", Created{Revision: at})
	w.create("sto_2", Created{Revision: at})
	place("sto_1", "", "before it starts")
	work := begin("sto_1")
	place("sto_1", "host 2", "at the work")
	w.pass(time.Hour)
	begin("sto_2")
	w.pass(time.Hour)
	finish(work, satelle)
	place("sto_1", "host 2", "between the work and the gate")
	w.pass(time.Hour)
	look := begin("sto_1")
	w.must(w.book.Lapse("sto_2", "host 2", "it stopped", satelle))
	place("sto_2", "", "after a lapse")
	finish(look, satelle)
	place("sto_1", "", "while a person is asked")
	w.pass(time.Hour)
	if one, two := w.item("sto_1"), w.item("sto_2"); one.worked != 3*time.Hour || one.crowd != 5*time.Hour || two.worked != 2*time.Hour || two.crowd != 4*time.Hour {
		t.Errorf("AC3: at work for %s and %s, and among others for %s and %s", one.worked, two.worked, one.crowd, two.crowd)
	}
	applied, state := w.fold()
	if f := applied.Flow(state, w.now()); f != (Flow{}) {
		t.Errorf("AC4: a first step is parked: %+v", f)
	}
	finish(begin("sto_1"), owner)
	begin("sto_1")
	place("sto_1", "", "at the next step before it starts")
	if applied, state := w.fold(); applied.Flow(state, w.now()) != (Flow{Parked: 1, Waiting: 1}) {
		t.Errorf("AC4: what is due at the next step is not parked: %+v", applied.Flow(state, w.now()))
	}
	finish(begin("sto_1"), satelle)
	ask := begin("sto_1")
	place("sto_1", "", "while the question is sent")
	finish(ask, satelle)
	place("sto_1", "", "while an answer from outside is awaited")

	due := w.due(KindCommand, "sto_2")[0]
	w.must(w.book.Do(due, satelle, "host 1"))
	finish(due, satelle)
	place("sto_2", "host 1", "between the work and the gate")
	w.must(w.book.await(w.due(KindCommand, "sto_2")[0], "its agent is at its limit", satelle))
	place("sto_2", "", "while an agent is at its limit")
}

func TestAC4AHeldStoryIsNewUntilItLeavesTheStepWhereStoriesWait(t *testing.T) {
	t.Parallel()
	flow := Workflow{Name: "small", Start: "inbox", Waits: "backlog", Steps: map[string]Step{
		"inbox": {}, "backlog": {Command: "it", Pass: "plan"}, "plan": {Command: "it", Pass: "last"}, "last": {End: true}},
		Routes: []Route{{From: []string{"inbox"}, To: "backlog"}}}
	w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"}})
	counts := func(isNew bool, want Flow, when string) {
		t.Helper()
		applied, state := w.fold()
		if got := applied.New(state.Items["sto_1"]); got != isNew {
			t.Errorf("AC4: %s it is new: %v", when, got)
		}
		if got := applied.Flow(state, w.now()); got != want {
			t.Errorf("AC4: %s the flow is %+v and not %+v", when, got, want)
		}
	}
	w.create("sto_1", Created{Revision: Revision{ID: "one"}})
	counts(true, Flow{}, "in the inbox")
	w.approve("sto_1")
	w.at("sto_1", "backlog")
	counts(true, Flow{}, "in the backlog")
	work := w.due(KindCommand, "sto_1")[0]
	w.must(w.book.Do(work, satelle, "host 1"))
	w.must(w.book.Finish(work.Answer(Passed, ""), satelle))
	w.must(w.book.Do(w.due(KindMove, "sto_1")[0], satelle, ""))
	w.at("sto_1", "plan")
	counts(false, Flow{Parked: 1, Waiting: 1}, "past the backlog")
}

func TestTheHistoryIsJudgedPastThePlacesOfTheMachines(t *testing.T) {
	t.Parallel()
	f := newFactory(t, Parallel{Limit: 2, Reach: 6, History: Duration(7 * 24 * time.Hour), Least: 3, Raise: Duration(6 * time.Hour), Waiting: 2})
	is := func(when string, number, history int, by string) {
		t.Helper()
		if got := f.asks(); got.Number != number || got.History != history || got.By != by {
			t.Fatalf("%s it is %+v, and not %d by %s with a history that allows %d", when, got, number, by, history)
		}
	}
	is("with nothing that ended", 2, 6, ByMachines)
	f.slowed()
	is("after the first lowering", 2, 5, ByMachines)
	f.pass(10 * time.Hour)
	is("while the history holds nothing back", 2, 5, ByMachines)
	for want := 4; want >= 2; want-- {
		for range f.Least {
			f.together("small", 1, 10*time.Minute)
		}
		is("after one more lowering", 2, want, map[bool]string{true: ByHistory, false: ByMachines}[want == 2])
	}
	f.pass(5 * time.Hour)
	is("before the time to try one more", 2, 2, ByHistory)
	f.pass(time.Hour)
	is("when one more may be tried", 2, 3, ByMachines)

	f.Limit, f.Reach, f.load = 4, 8, 4
	is("when a machine joined", 3, 3, ByHistory)
	f.Limit, f.Reach, f.load = 1, 5, 1
	_, state := f.fold()
	if now := f.Now(state.Pace); now.Number != 1 || now.Limit != 1 || now.Allows() != 3 {
		t.Errorf("as soon as machines left it is %+v", now)
	}
	is("when machines left", 1, 3, ByMachines)
	f.Limit, f.Reach, f.load = 4, 8, 4
	is("when they came back", 3, 3, ByHistory)

	hard := Parallel{Limit: 4}
	_, state = f.fold()
	if now := hard.Now(state.Pace); now.By != ByLimit || now.Number != 4 {
		t.Errorf("as soon as a hard limit is set it is %+v", now)
	}
}

func (w *world) passesPlace(a Action) {
	w.t.Helper()
	w.passed(a)
	w.must(w.book.Note(OpLeft, a.Item, Action{Cause: CauseTurn, Reason: "another factory has it"}, satelle))
}

func TestTheWaitAfterAPlacePassedOnCountsAgainstNoLimit(t *testing.T) {
	t.Parallel()
	yields := func(t *testing.T, gates ...[]string) *world {
		w := withoutPlace(t, func(s *Step) { s.NoPlace, s.Needs, s.Gates, s.Limit = false, nil, gates, Duration(time.Hour) },
			map[string]Gate{"boss": {Person: "ann"}, "legal": {Ask: "it", Answer: "it", Limit: Duration(30 * time.Minute)}})
		w.atSecond("sto_1")
		a := w.beginsNext("sto_1")
		w.pass(10 * time.Minute)
		w.passesPlace(a)
		return w
	}
	over := func(w *world) bool { return len(w.due(KindMove, "sto_1")) != 0 }
	look := func(w *world) Action {
		w.t.Helper()
		return w.first(KindCommand, "sto_1")
	}
	for name, waits := range map[string]func(*world){
		"a wait": func(w *world) { w.pass(5 * time.Hour) },
		"a time without a prime": func(w *world) {
			from := w.now()
			w.pass(time.Hour)
			w.must(w.book.Away(from, satelle))
			w.must(w.book.Away(from, satelle))
		},
		"a hold": func(w *world) {
			w.must(w.book.Pause("sto_1", "", time.Time{}, "later", orchestrator))
			w.pass(time.Hour)
			w.must(w.book.Unpause("sto_1", "now", orchestrator))
		},
		"an agent at its limit": func(w *world) {
			w.must(w.book.await(look(w), "its agent is at its limit", satelle))
			w.pass(time.Hour)
			w.must(w.book.resume("sto_1", satelle))
		},
		"a machine that nobody can work on": func(w *world) {
			stays := func(Trouble) bool { return false }
			w.must(w.book.Troubled([]Trouble{{Key: "away", Kind: KindLimit, For: ForNobody, Title: "it is away", Items: []string{"sto_1"}, Rests: true}}, stays, satelle))
			w.pass(time.Hour)
			w.must(w.book.Troubled(nil, stays, satelle))
		},
	} {
		w := yields(t, []string{"look"})
		w.pass(time.Hour)
		waits(w)
		w.pass(time.Hour)
		if over(w) {
			t.Errorf("%s counts against the limit of the step\n%s", name, w.history("sto_1"))
			continue
		}
		a := look(w)
		if a.Attempt != 1 || w.item("sto_1").Work == nil {
			t.Errorf("%s: the gate is due as attempt %d, after the work %+v", name, a.Attempt, w.item("sto_1").Work)
		}
		w.must(w.book.Do(a, satelle, "host 2"))
		if w.pass(49 * time.Minute); over(w) {
			t.Errorf("%s: the step has less than its own time\n%s", name, w.history("sto_1"))
		}
		if w.pass(2 * time.Minute); !over(w) {
			t.Errorf("%s: the step has no limit any more\n%s", name, w.history("sto_1"))
		}
	}

	w := yields(t, []string{"legal", "look"})
	ask := w.first(KindAsk, "sto_1")
	w.must(w.book.Do(ask, satelle, "host 1"))
	w.passed(ask)
	if w.pass(31 * time.Minute); len(w.due(KindExpire, "sto_1")) != 1 {
		t.Errorf("a gate that was asked has no limit while its item waits for a place\n%s", w.history("sto_1"))
	}

	w = yields(t, []string{"boss"})
	if w.pass(51 * time.Minute); !over(w) {
		t.Errorf("the wait for a person alone stops the limit of the step\n%s", w.history("sto_1"))
	}
}

func TestTheResultOfARunIsRecordedBeforeItsPlaceIsGivenUp(t *testing.T) {
	t.Parallel()
	flow := Workflow{Name: "small", Start: "first", Steps: map[string]Step{"first": {Command: "it", Gates: [][]string{{"look"}}, Limit: Duration(time.Hour), Pass: "last"}, "last": {End: true}}}
	for name, aside := range map[string]bool{"a run that ends": false, "a result that was set aside": true} {
		w := newWorld(t, &Set{Workflows: map[string]Workflow{"small": flow}, Rules: Rules{Default: "small"}, Gates: map[string]Gate{"look": {Command: "it"}}})
		w.create("sto_1", Created{})
		full := aside
		w.loop.Take = func(Action) (string, []string) {
			if full {
				return "", []string{"host-1"}
			}
			return "host-1", nil
		}
		w.loop.Runners[KindCommand] = fake(func(_ context.Context, a Action) Report {
			full = true
			return Report{Verdict: Passed, Left: a.Gate == ""}
		})
		if aside {
			w.loop.Had = func(a Action) (*Report, Action, bool) {
				if a.Gate != "" {
					return nil, Action{}, false
				}
				return &Report{Verdict: Passed, Left: true, From: "event"}, Action{Worker: "host-2"}, false
			}
		}
		w.settle()
		it := w.item("sto_1")
		if it.Step != "first" || it.Work == nil || it.Work.Verdict != Passed || it.Place != "" || it.Yielded.IsZero() || len(it.Open) != 0 {
			t.Fatalf("%s: the item is %+v\n%s", name, it, w.history("sto_1"))
		}
		w.pass(5 * time.Hour)
		full = false
		w.until("sto_1", "last")
	}
}
