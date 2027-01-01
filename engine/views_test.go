package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func (y *yard) viewed() map[string][]string {
	y.t.Helper()
	applied, state := y.fold()
	due, err := y.book.Due()
	y.must(err)
	all := map[string][]string{}
	for _, v := range Views(applied, state, due, y.now(), nil) {
		for _, e := range v.Entries {
			at := v.Kind + "/" + v.Name
			all[at] = append(all[at], e.ID+e.Queue)
		}
	}
	return all
}

const (
	queued = "[steps.check]\nqueue = \"train\"\npass = \"over\"\n\n[steps.loose]\ngates = [\"slow\"]\npass = \"over\"\n"
	train  = "[queues.train]\nworkflow = \"cart\"\nstart = \"person\"\nmin = 9\n\n[gates.slow]\ncommand = \"slow\"\n"
)

func viewsYard(t *testing.T, changes ...func(*Set)) *yard {
	t.Helper()
	set := lineSet(t, "[steps.check]\ncommand = \"build\"\npass = \"over\"\n", queued, "[gates.room]\ncommand = \"room\"\nroom = \"7d\"\n", train, byRoute, "gates = [\"shape\"]\n",
		"[[route]]\nfrom = [\"aside\"]", "[[route]]\nfrom = [\"door\"]\nto = \"yard\"\n\n[[route]]\nfrom = [\"yard\"]\nto = \"check\"\n\n[[route]]\nfrom = [\"yard\"]\nto = \"loose\"\n\n[[route]]\nfrom = [\"aside\"]")
	set.Workflows["cart"] = Workflow{Name: "cart", Start: "roll", Steps: map[string]Step{"roll": {Command: "build", Pass: "rolled"}, "rolled": {End: true, Carried: "pass"}}}
	for _, change := range changes {
		change(set)
	}
	y := &yard{world: newWorld(t, nil), most: 1000}
	if _, err := y.book.Apply(set, owner); err != nil {
		t.Fatal(err)
	}
	return y
}

func TestViewsPutWhatHoldsTheMostBackFirst(t *testing.T) {
	t.Parallel()
	y := viewsYard(t)
	want := map[string][]string{}
	for at, step := range map[string]string{"before/door": "door", "start/yard": "yard", "queues/train": "check", "waiting/": "loose"} {
		var ids []string
		for i := range 4 {
			id := fmt.Sprintf("sto_%s_%d", step, i)
			y.create(id, Created{})
			if step != "door" {
				y.must(y.book.Move(id, "yard", "", "in", owner))
			}
			if step != "door" && step != "yard" {
				y.must(y.book.Move(id, step, "", "on", owner))
			}
			ids = append(ids, id)
		}
		want[at] = []string{ids[2], ids[1], ids[3], ids[0]}
		for on, n := range map[string]int{ids[1]: 1, ids[2]: 2, ids[3]: 1} {
			for i := range n {
				y.create(fmt.Sprintf("dep_%s_%d", on, i), Created{Tags: []string{"after:" + on}})
			}
		}
	}
	got := y.viewed()
	for at, ids := range want {
		mine := slices.DeleteFunc(got[at], func(id string) bool { return id[:4] == "dep_" })
		if !slices.Equal(mine, ids) {
			t.Errorf("%s holds %v, and not %v", at, mine, ids)
		}
	}
}

func TestEachOpenItemIsInOneView(t *testing.T) {
	t.Parallel()
	y := viewsYard(t)
	places := map[string]string{"sto_runs": "running/", "sto_stopped": "needs/", "sto_paused": "hold/", "sto_door": "before/door", "sto_yard": "start/yard", "sto_queue": "queues/train", "sto_shelf": "waiting/", "sto_loose": "waiting/"}
	for id := range places {
		y.create(id, Created{})
		if id != "sto_door" {
			y.must(y.book.Move(id, "yard", "", "in", owner))
		}
	}
	y.create("sto_ended", Created{})
	y.must(y.book.Move("sto_ended", "gone", "", "no", owner))
	for id, to := range map[string]string{"sto_stopped": "aside", "sto_queue": "check", "sto_shelf": "shelf", "sto_loose": "loose"} {
		y.must(y.book.Move(id, to, "", "on", owner))
	}
	y.must(y.book.Pause("sto_paused", "", time.Time{}, "later", orchestrator))
	y.must(y.book.Revise("sto_runs", Revision{ID: "made"}, satelle))
	y.must(y.book.Do(y.due(KindCommand, "sto_runs")[0], satelle, "host 1"))
	got := map[string]string{}
	for at, ids := range y.viewed() {
		for _, id := range ids {
			if was := got[id]; was != "" {
				t.Errorf("%s is in %s and in %s", id, was, at)
			}
			got[id] = at
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(places) {
		t.Errorf("the views hold\n%v\nand not\n%v", got, places)
	}
}

func (y *yard) coming() []string {
	y.t.Helper()
	applied, state := y.fold()
	due, err := y.book.Due()
	y.must(err)
	var idle []string
	for _, v := range Views(applied, state, due, y.now(), nil) {
		if !slices.Contains([]string{InActions, InRunning, InStopped, InHold}, v.Kind) {
			for _, e := range v.Entries {
				idle = append(idle, e.ID)
			}
		}
	}
	return Coming(applied, state, due, y.now(), idle)
}

func TestWhatComesNextIsPastTheBacklogAndNeedsNobody(t *testing.T) {
	t.Parallel()
	y := viewsYard(t, func(set *Set) {
		q := set.Queues["train"]
		q.Min = 1
		set.Queues["train"] = q
		flow := set.Workflows["line"]
		flow.Steps["desk"], flow.Steps["attic"] = Step{}, Step{Park: true, For: ForOrchestrator}
		flow.Routes = append(flow.Routes, Route{From: []string{"yard"}, To: "desk"}, Route{From: []string{"*"}, To: "attic"}, Route{From: []string{"desk"}, To: "over"})
		set.Workflows["line"] = flow
	})
	brings := func(id string, steps ...string) {
		t.Helper()
		y.create(id, Created{})
		for _, step := range steps {
			y.must(y.book.Move(id, step, "", "on", owner))
		}
	}
	brings("sto_carried", "yard", "check")
	task := y.queued(KindOffer)
	y.must(y.book.Do(task, owner, ""))
	for id, steps := range map[string][]string{
		"sto_queue": {"yard", "check"}, "sto_machine": {"yard", "loose"}, "sto_shelf": {"yard", "loose", "shelf"},
		"sto_door": nil, "sto_yard": {"yard"}, "sto_early": {"shelf"}, "sto_later": {"yard", "shelf"}, "sto_paused": {"yard", "loose"},
		"sto_person": {"yard", "loose", "aside"}, "sto_attic": {"yard", "loose", "attic"}, "sto_runs": {"yard", "loose"}, "sto_desk": {"yard", "desk"},
	} {
		brings(id, steps...)
	}
	y.must(y.book.Pause("sto_paused", "", time.Time{}, "later", orchestrator))
	y.must(y.book.Revise("sto_runs", Revision{ID: "made"}, satelle))
	y.must(y.book.Do(y.due(KindCommand, "sto_runs")[0], satelle, "host 1"))
	got := y.coming()
	slices.Sort(got)
	if want := []string{"sto_carried", "sto_machine", "sto_queue", "sto_shelf", task.Item}; !slices.Equal(got, want) {
		t.Errorf("next are %v, and not %v", got, want)
	}
}

func TestTheFirstInItsLineComesFirst(t *testing.T) {
	t.Parallel()
	y := viewsYard(t)
	for _, id := range []string{"sto_most", "sto_long", "sto_light", "sto_heavy"} {
		y.create(id, Created{})
		y.must(y.book.Move(id, "yard", "", "in", owner))
	}
	for _, on := range []string{"sto_most", "sto_heavy"} {
		for i := range 2 {
			y.create(fmt.Sprintf("dep_%s_%d", on, i), Created{Tags: []string{"after:" + on}})
		}
	}
	for _, to := range [][2]string{{"sto_long", "check"}, {"sto_most", "check"}, {"sto_light", "loose"}, {"sto_heavy", "loose"}} {
		y.pass(time.Hour)
		y.must(y.book.Move(to[0], to[1], "", "on", owner))
		y.must(y.book.Revise(to[0], Revision{ID: "made"}, satelle))
	}
	if got, want := y.coming(), []string{"sto_heavy", "sto_light", "sto_long", "sto_most"}; !slices.Equal(got, want) {
		t.Errorf("next are %v, and not %v", got, want)
	}
}

func TestActionsThatOnlyTheOperatorCanAnswerComeFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allowing(firstly(startingAt(t, "code")), 2))
	for i := range 6 {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, Created{Title: id})
		w.asks(id, toDo())
	}
	for _, id := range []string{"sto_4", "sto_2", "sto_3"} {
		w.must(w.book.Release(w.called(id).ID, "the account", orchestrator))
	}
	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	got := map[string][]string{}
	for _, v := range Views(applied, state, due, w.now(), nil) {
		for _, e := range v.Entries {
			if e.Call == nil {
				t.Fatalf("%s lists %s without its action", v.Label, e.ID)
			}
			got[v.Kind] = append(got[v.Kind], e.ID+" "+e.Call.Mark)
		}
	}
	if want := []string{"sto_2 the account", "sto_4 the account", "sto_0 ", "sto_1 ", "sto_5 "}; !slices.Equal(got[InActions], want) || !slices.Equal(got[InStopped], []string{"sto_3 the account"}) {
		t.Errorf("the views hold %q", got)
	}

	w = newWorld(t, manned(startingAt(t, "code")))
	for id, c := range map[string]*Call{"sto_1": toDo(), "sto_2": toAllow()} {
		w.create(id, Created{Title: id})
		w.asks(id, c)
	}
	applied, state = w.fold()
	due, err = w.book.Due()
	w.must(err)
	for _, v := range Views(applied, state, due, w.now(), nil) {
		if v.Kind == InActions && (len(v.Entries) != 2 || v.Entries[0].ID != "sto_2" || v.Entries[0].Call == nil || v.Entries[0].Call.Kind != CallAllow) {
			t.Errorf("a permission is not first, or without its action: %+v", v.Entries)
		}
	}

	w = newWorld(t, firstly(holding(t, "delivery.toml", "to = \"backlog\"\nby = [\"owner\"]", "to = \"backlog\"\nby = [\"owner\", \"orchestrator\"]", "delivery.toml", `gates = ["plan-review"]`, `gates = ["owner"]`)))
	for _, id := range []string{"sto_moves", "sto_unmarked", "sto_marked"} {
		w.create(id, Created{Title: id})
	}
	w.create("sto_gate", Created{Title: "sto_gate", Tags: []string{"risk:high"}})
	w.asks("sto_unmarked", toDo())
	w.asks("sto_marked", toDo())
	w.must(w.book.Release(w.called("sto_marked").ID, "the account", orchestrator))
	w.approve("sto_gate")
	w.settle()
	applied, state = w.fold()
	due, err = w.book.Due()
	w.must(err)
	var asked []string
	for _, e := range Views(applied, state, due, w.now(), nil)[0].Entries {
		asked = append(asked, e.ID+" "+e.Asks)
	}
	if want := []string{"sto_marked operator", "sto_gate operator", "sto_moves orchestrator", "sto_unmarked orchestrator"}; !slices.Equal(asked, want) {
		t.Errorf("Actions holds %q, and not %q", asked, want)
	}
}

func TestAStuckTrialIsForTheOrchestratorAndNamedWithItsStory(t *testing.T) {
	t.Parallel()
	w := tryingOut(t)
	commit := w.item("sto_1").Revision.ID
	want := map[string]struct{ kind, reason string }{
		"try_stayed":   {InStopped, "at work cannot go on: "},
		"try_parked":   {InStopped, "at aside cannot go on: stop"},
		"try_approval": {InStopped, "at door cannot go on: waits for a move to yard"},
		"try_person":   {InStopped, "at work cannot go on: gate boss asks owner"},
		"try_action":   {InStopped, "at work cannot go on: waits for the orchestrator, action "},
		"try_hold":     {InHold, "at work cannot go on: on hold until it is taken off: not now"},
	}
	for id := range want {
		w.trialOf(id, commit, tryOut+waysOut)
		if id != "try_approval" {
			w.stays(id)
		}
	}
	w.must(w.book.Move("try_parked", "aside", "", "stop", owner))
	w.must(w.book.Move("try_person", "sold", "", "enough", owner))
	w.asks("try_action", toDo())
	w.pause("try_hold")
	w.settle()
	w.trialOf("try_runs", commit, tryOut+waysOut)
	w.must(w.book.Move("try_runs", "yard", "", "agreed", owner))
	w.does(KindMove, "try_runs")
	w.does(KindCommand, "try_runs")

	applied, state := w.fold()
	due, err := w.book.Due()
	w.must(err)
	got := map[string][]string{}
	for _, v := range Views(applied, state, due, w.now(), nil) {
		for _, e := range v.Entries {
			got[e.ID] = append(got[e.ID], v.Kind)
		}
	}
	stuck := StuckTrials(applied, state, w.now())
	for id, c := range want {
		if !slices.Equal(got[id], []string{c.kind}) {
			t.Errorf("%s is in %v and not in %s", id, got[id], c.kind)
		}
		if !slices.ContainsFunc(stuck, func(e Entry) bool {
			return e.ID == "sto_1" && e.Title == "The change" && e.Step == "door" && strings.HasPrefix(e.What, "its trial "+id+" "+c.reason) && !e.Since.IsZero()
		}) {
			t.Errorf("no entry says of %s that it is %s: %+v", id, c.reason, stuck)
		}
	}
	if len(stuck) != len(want) || !slices.Equal(got["try_runs"], []string{InRunning}) {
		t.Errorf("a trial that runs is in %v, and stuck are %+v", got["try_runs"], stuck)
	}
	idle := append(slices.Collect(maps.Keys(want)), "try_runs")
	if next := Coming(applied, state, due, w.now(), idle); !slices.Equal(next, []string{"try_runs"}) {
		t.Errorf("a trial that cannot go on does not go on by itself, and next are %v", next)
	}
	for _, h := range Holding(applied, state, w.now()) {
		if h.Asks != (h.ID == "sto_1") {
			t.Errorf("%s asks a person: %t", h.ID, h.Asks)
		}
	}
}

func TestEachEntrySaysHowItsItemStands(t *testing.T) {
	t.Parallel()
	y := viewsYard(t, func(set *Set) {
		flow := set.Workflows["line"]
		flow.Steps["attic"], flow.Steps["desk"] = Step{Park: true, For: ForOrchestrator}, Step{Park: true, For: ForPerson}
		flow.Routes = append(flow.Routes, Route{From: []string{"*"}, To: "attic"}, Route{From: []string{"*"}, To: "desk"})
		set.Workflows["line"] = flow
	})
	want := map[string]string{"sto_runs": "", "sto_asks": Operator, "sto_moves": Orchestrator, "sto_stopped": ForOrchestrator, "sto_paused": StandsOnHold, "sto_shelf": StandsOnHold, "sto_door": StandsBacklog, "sto_yard": StandsBacklog,
		"sto_queue": StandsNext, "sto_loose": StandsNext}
	for id := range want {
		y.create(id, Created{})
		if id != "sto_door" && id != "sto_shelf" {
			y.must(y.book.Move(id, "yard", "", "in", owner))
		}
	}
	for id, to := range map[string]string{"sto_asks": "desk", "sto_moves": "aside", "sto_stopped": "attic", "sto_shelf": "shelf", "sto_queue": "check", "sto_loose": "loose"} {
		y.must(y.book.Move(id, to, "", "on", owner))
	}
	y.must(y.book.Pause("sto_paused", "", time.Time{}, "later", orchestrator))
	y.must(y.book.Revise("sto_runs", Revision{ID: "made"}, satelle))
	y.must(y.book.Do(y.due(KindCommand, "sto_runs")[0], satelle, "host 1"))
	applied, state := y.fold()
	due, err := y.book.Due()
	y.must(err)
	for _, v := range Views(applied, state, due, y.now(), nil) {
		for _, e := range v.Entries {
			if e.ID != "" && e.Stands != want[e.ID] {
				t.Errorf("%s under %s stands with %q, and not %q", e.ID, v.Label, e.Stands, want[e.ID])
			}
			delete(want, e.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("in no view are %v", want)
	}
}

func TestAHoldHidesNoOpenAction(t *testing.T) {
	t.Parallel()
	asked := func(t *testing.T, set *Set) *world {
		w := newWorld(t, set)
		w.create("sto_1", Created{})
		w.asks("sto_1", toDecide())
		return w
	}
	for name, c := range map[string]struct {
		id, kind, asks string
		open           func(t *testing.T) *world
	}{
		"for the operator": {"sto_1", InActions, Operator, func(t *testing.T) *world { return asked(t, manned(startingAt(t, "code"))) }},
		"passed on to the operator": {"sto_1", InActions, Operator, func(t *testing.T) *world {
			w := asked(t, firstly(startingAt(t, "code")))
			w.must(w.book.Release(w.called("sto_1").ID, "the account", orchestrator))
			return w
		}},
		"for the orchestrator first": {"sto_1", InActions, Orchestrator, func(t *testing.T) *world { return asked(t, firstly(startingAt(t, "code"))) }},
		"refused by its review": {"sto_1", InActions, Orchestrator, func(t *testing.T) *world {
			w := asked(t, judging(startingAt(t, "code"), 9))
			w.judges("judge-decide", Failed)
			w.settle()
			w.isFor("sto_1", ForOrchestrator)
			return w
		}},
		"still in review": {"sto_1", InHold, "", func(t *testing.T) *world { return asked(t, judging(startingAt(t, "code"), 9)) }},
		"over the limit": {"sto_2", InHold, "", func(t *testing.T) *world {
			w := asked(t, allowing(startingAt(t, "code"), 1))
			w.create("sto_2", Created{})
			w.asks("sto_2", toDecide())
			return w
		}},
		"of a trial": {"try_1", InHold, "", func(t *testing.T) *world {
			w := tryingOut(t)
			w.trialOf("try_1", w.item("sto_1").Revision.ID, tryOut+waysOut)
			w.stays("try_1")
			w.asks("try_1", toDecide())
			return w
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.open(t)
			w.pass(time.Hour)
			w.pause(c.id)
			w.pass(time.Hour)
			held := *w.item(c.id).Paused
			stands := func(when, kind, asks string, since time.Time) {
				t.Helper()
				applied, state := w.fold()
				due, err := w.book.Due()
				w.must(err)
				for _, v := range Views(applied, state, due, w.now(), nil) {
					for _, e := range v.Entries {
						if e.ID == c.id && (v.Kind != kind || e.Asks != asks || !e.Since.Equal(since)) {
							t.Errorf("%s it is in %s for %q since %s, and not in %s for %q since %s", when, v.Kind, e.Asks, e.Since, kind, asks, since)
						}
					}
				}
			}
			if c.kind == InHold {
				stands("on hold", InHold, "", held.At)
				return
			}
			stands("on hold", InActions, c.asks, w.called(c.id).At)
			if w.called(c.id).For == ForOrchestrator {
				w.must(w.book.Release(w.called(c.id).ID, "it is needed", orchestrator))
				stands("once it is passed on", InActions, Operator, w.called(c.id).At)
			}
			w.replies(c.id, "2", "")
			stands("after the answer", InHold, "", held.At)
			if now := w.item(c.id).Paused; now == nil || *now != held {
				t.Errorf("the answer changes the hold from %+v to %+v", held, now)
			}
			if kinds := w.kinds(c.id); !slices.Equal(kinds, []Kind{KindWait}) {
				t.Errorf("after the answer %v is due", kinds)
			}
		})
	}
}
