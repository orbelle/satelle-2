package engine

import (
	"fmt"
	"slices"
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

func viewsYard(t *testing.T) *yard {
	t.Helper()
	set := lineSet(t, "[steps.check]\ncommand = \"build\"\npass = \"over\"\n", queued, "[gates.room]\ncommand = \"room\"\nroom = \"7d\"\n", train, byRoute, "gates = [\"shape\"]\n",
		"[[route]]\nfrom = [\"aside\"]", "[[route]]\nfrom = [\"door\"]\nto = \"yard\"\n\n[[route]]\nfrom = [\"yard\"]\nto = \"check\"\n\n[[route]]\nfrom = [\"yard\"]\nto = \"loose\"\n\n[[route]]\nfrom = [\"aside\"]")
	set.Workflows["cart"] = Workflow{Name: "cart", Start: "roll", Steps: map[string]Step{"roll": {Command: "build", Pass: "rolled"}, "rolled": {End: true, Carried: "pass"}}}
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
}
