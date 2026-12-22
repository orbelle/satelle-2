package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type past struct {
	at    int
	hours []float64
}

func (p past) into(state State, cause string, ended time.Time) {
	for _, h := range p.hours {
		worked := time.Duration(h * float64(time.Hour))
		id := fmt.Sprintf("sto_%d", len(state.Items))
		state.Items[id] = &Item{ID: id, Ended: true, Entered: ended, Last: Action{Cause: cause}, worked: worked, crowd: worked * time.Duration(p.at)}
	}
}

func TestAC3TheNumberFollowsWhatWasFinished(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	p := Parallel{Limit: 6, History: Duration(24 * time.Hour), Least: 3, Waiting: 6}
	for _, c := range []struct {
		name  string
		past  []past
		later time.Duration
		last  int
		want  int
		why   string
	}{
		{"nothing has ended", nil, 0, 0, 6, ""},
		{"too little has ended", []past{{4, []float64{4, 4, 4}}, {6, []float64{9, 9, 9}}}, 0, 0, 6, ""},
		{"more at work finished more", []past{{4, []float64{4, 4, 4, 4}}, {6, []float64{5, 5, 5, 5}}}, 0, 0, 6, ""},
		{"more at work finished no more", []past{{4, []float64{4, 4, 4, 4}}, {6, []float64{8, 8, 8, 8}}}, 0, 0, 5, "6 at once finish 0.75 an hour and 4 finish 1.00"},
		{"the same is no more", []past{{3, []float64{3, 3, 3, 3}}, {5, []float64{5, 5, 5, 5}}}, 0, 0, 4, "5 at once finish 1.00 an hour and 3 finish 1.00"},
		{"it stays while the history says so", []past{{4, []float64{4, 4, 4, 4}}, {6, []float64{8, 8, 8, 8}}}, 23 * time.Hour, 5, 5, "6 at once"},
		{"it rises when that is too old", []past{{4, []float64{4, 4, 4, 4}}, {6, []float64{8, 8, 8, 8}}}, 25 * time.Hour, 5, 6, ""},
	} {
		state := State{Items: map[string]*Item{}}
		for _, past := range c.past {
			past.into(state, CausePass, now)
		}
		if c.last != 0 {
			state.Pace = Pace{Number: c.last, Limit: 6, History: c.last, By: ByHistory, Reason: "6 at once finished no more"}
		}
		pace, _ := Applied{}.Pace(state, now.Add(c.later), p, 9, "")
		by := ByHistory
		if c.want == p.Limit {
			by = ByLimit
		}
		if pace.Number != c.want || pace.By != by || !strings.Contains(pace.Reason, c.why) {
			t.Errorf("AC3: %s: %+v", c.name, pace)
		}
	}
}

func TestAC5AReasonOfTheLoadIsNotGivenForTheHistory(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	state := State{Items: map[string]*Item{}, Pace: Pace{Number: 2, Limit: 6, History: 4, By: ByLoad, Reason: "the machine is hot"}}
	past{2, []float64{2, 2, 2, 2}}.into(state, CausePass, now)
	past{4, []float64{3, 3, 3.9, 5, 5}}.into(state, CausePass, now)
	pace, _ := Applied{}.Pace(state, now, Parallel{Limit: 6, History: Duration(24 * time.Hour), Least: 3, Waiting: 6}, 6, "")
	if want := (Pace{Number: 4, Limit: 6, History: 4, By: ByHistory, Reason: "more at once finished no more"}); pace != want {
		t.Errorf("AC5: %+v", pace)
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

func TestAC3OneSlowOrFailedStoryChangesNothing(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	p := Parallel{Limit: 6, History: Duration(24 * time.Hour), Least: 3, Waiting: 6}
	for _, base := range []struct {
		past []past
		want int
	}{
		{[]past{{4, []float64{4, 4, 4}}, {6, []float64{5, 5, 5}}}, 6},
		{[]past{{4, []float64{4, 4, 4, 4}}, {6, []float64{5, 5, 6, 7}}}, 6},
		{[]past{{4, []float64{4, 4, 4, 4}}, {6, []float64{8, 8, 8, 8}}}, 5},
	} {
		state := State{Items: map[string]*Item{}}
		for _, past := range base.past {
			past.into(state, CausePass, now)
		}
		first, _ := Applied{}.Pace(state, now, p, 9, "")
		if first.Number != base.want {
			t.Fatalf("AC3: %v gives %+v", base.past, first)
		}
		state.Pace = first
		for at := range 7 {
			for _, one := range []struct {
				cause string
				hours float64
			}{{CausePass, 1000}, {CausePass, 0.01}, {CauseRequest, 1}, {CauseFail, 1}} {
				if at == 0 {
					continue
				}
				id := fmt.Sprintf("sto_%d", len(state.Items))
				past{at, []float64{one.hours}}.into(state, one.cause, now)
				if pace, changed := (Applied{}).Pace(state, now, p, 9, ""); changed {
					t.Errorf("AC3: one story at %d, %+v, makes of %v %+v", at, one, base.past, pace)
				}
				delete(state.Items, id)
			}
		}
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
	place("sto_1", "host 2", "while the question is sent")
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
