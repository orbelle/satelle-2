package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	storyFlow = `name = "story"
start = "first"
stuck = "aside"

[steps.first]
gates = [["shape", "size"]]
pass = "build"
fail = "aside"

[steps.build]
command = "build"
pass = "ready"
fail = "aside"

[steps.ready]
queue = "train"
pass = "done"
fail = "aside"

[steps.done]
end = true

[steps.aside]
park = true

[[route]]
from = ["aside"]
to = "@prior"

[gates.shape]
command = "shape"

[gates.size]
command = "size"
when = { tag = "sized" }

[gates.outside]
ask = "outside-ask"
answer = "outside-answer"

[queues.train]
workflow = "release"
start = "auto"
min = 1

[workflows]
default = "story"
`
	releaseFlow = `name = "release"
start = "merge"
stuck = "aside"

[steps.merge]
command = "merge"
pass = "out"
fail = "aside"

[steps.out]
end = true
carried = "pass"

[steps.aside]
park = true

[[route]]
from = ["aside"]
to = "@prior"
`
)

var inOrder = []string{"tsk_00000002", "tsk_00000001", "begun_2", "begun_1", "new_2", "new_1"}

func newOrder(t *testing.T, changes ...string) *world {
	t.Helper()
	dir := t.TempDir()
	r := strings.NewReplacer(changes...)
	for name, text := range map[string]string{"one.toml": storyFlow, "two.toml": releaseFlow} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(r.Replace(text)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := newWorld(t, loaded(t, dir))
	passes := fake(func(context.Context, Action) Report { return Report{Verdict: Passed} })
	unanswered := fake(func(context.Context, Action) Report { return Report{Verdict: Cannot} })
	w.loop.Runners = map[Kind]Runner{KindCommand: passes, KindAsk: passes, KindCheck: unanswered}
	return w
}

func (w *world) takes(rule func(Action) (takes, full bool)) func(Action) (string, []string) {
	return func(a Action) (worker string, behind []string) {
		takes, full := rule(a)
		if takes {
			worker = w.loop.Worker
		}
		if full {
			behind = []string{w.loop.Worker}
		}
		return worker, behind
	}
}

func (w *world) bring(id string, places int) {
	w.t.Helper()
	w.create(id, Created{})
	w.loop.Take = w.takes(func(a Action) (bool, bool) {
		if a.Item != id || places == 0 {
			return false, false
		}
		places--
		return true, false
	})
	w.settle()
}

func (w *world) onePlace(a Action) (bool, bool) {
	taken := len(w.loop.live(func(it *Item) bool { return it.ID != a.Item && it.held(w.loop.Worker) })) != 0
	return !taken, taken
}

func (w *world) starts() (ids []string) {
	for _, e := range w.store.events {
		if e.Operation == OpStarted {
			ids = append(ids, e.Subject)
		}
	}
	return ids
}

func (w *world) sixWait() {
	w.t.Helper()
	for _, id := range []string{"new_1", "new_2"} {
		w.bring(id, 0)
	}
	for _, id := range []string{"begun_1", "begun_2"} {
		w.bring(id, 1)
	}
	for _, id := range []string{"carried_1", "carried_2"} {
		w.bring(id, 2)
	}
	w.pass(time.Minute)
	for _, id := range []string{"new_1", "begun_1", "tsk_00000001"} {
		w.write(id, "more.txt", "more\n")
	}
	w.loop.Take = w.takes(func(Action) (bool, bool) { return false, false })
	w.settle()
}

func (w *world) oneByOne() []string {
	w.t.Helper()
	before := len(w.starts())
	w.loop.Take = w.takes(w.onePlace)
	w.settle()
	return w.starts()[before:]
}

func TestAC5APlaceGoesToTasksThenBegunThenNew(t *testing.T) {
	t.Parallel()
	w := newOrder(t)
	w.sixWait()
	want := []string{"tsk_00000002", "tsk_00000001", "begun_2", "tsk_00000003", "begun_1", "tsk_00000004",
		"new_2", "new_2", "tsk_00000005", "new_1", "new_1", "tsk_00000006"}
	if got := w.oneByOne(); !slices.Equal(got, want) {
		t.Fatalf("the place went to\n%v\nand not to\n%v", got, want)
	}
}

func TestAC1ARequestedMoveWaitsFromWhenItWasAskedFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	w.must(w.book.Move("sto_1", "blocked", "", "later", owner))
	w.settleTo("sto_1", KindWait)
	w.pass(7 * 24 * time.Hour)
	w.create("sto_2", Created{})
	w.settleTo("sto_2", KindAgent)
	w.pass(time.Hour)
	w.must(w.book.Move("sto_1", "cancelled", "", "not needed", owner))
	due, err := w.book.Due()
	w.must(err)
	if len(due) != 2 || due[0].Item != "sto_2" || due[1].Item != "sto_1" || !due[0].Works() || !due[1].Works() {
		t.Fatalf("%+v", due)
	}
}

func TestAC2ANewItemWaitsOnlyBehindWhatWaitsForAPlace(t *testing.T) {
	t.Parallel()
	const command = `command = "build"`
	for _, c := range []struct {
		name   string
		build  string
		first  int
		full   bool
		refuse bool
		starts bool
		on     string
	}{
		{"a place", command, 1, true, true, false, ""},
		{"a place, and the new one goes to another machine", command, 1, true, true, true, "host 2"},
		{"something else", command, 1, false, true, true, ""},
		{"a person", `person = "owner"`, 1, false, false, true, ""},
		{"an answer from outside", `gates = ["outside"]`, 2, false, false, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newOrder(t, command, c.build)
			w.bring("new_1", 0)
			w.bring("begun_1", c.first)
			if it := w.item("begun_1"); it.Step != "build" {
				t.Fatalf("it has not begun: %s", w.history("begun_1"))
			}
			w.loop.Take = w.takes(w.onePlace)
			if c.refuse {
				w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item == "new_1", a.Item == "begun_1" && c.full })
			}
			if take := w.loop.Take; c.on != "" {
				w.loop.Take = func(a Action) (string, []string) {
					worker, full := take(a)
					if worker != "" {
						worker = c.on
					}
					return worker, full
				}
			}
			w.settle()
			if got := slices.Contains(w.starts(), "new_1"); got != c.starts {
				t.Fatalf("the new item was started: %t", got)
			}
		})
	}
}

func TestAC2AnItemThatHoldsItsPlaceGoesOnWhileAnotherWaitsForOne(t *testing.T) {
	t.Parallel()
	w := newOrder(t)
	w.bring("begun_1", 1)
	w.create("new_1", Created{Tags: []string{"sized"}})
	asked := map[string]int{}
	w.loop.Take = w.takes(func(a Action) (bool, bool) {
		k := a.Item + a.Gate
		asked[k]++
		if a.Item == "begun_1" {
			return false, asked[k] > 1
		}
		return a.Gate == "shape" || asked[k] > 1, false
	})
	w.settle()
	if it := w.item("new_1"); it.Step != "build" {
		t.Fatalf("it holds a place and does not go on\n%s", w.history("new_1"))
	}
}

func TestAC2AnItemAtTheLimitOfItsAgentHoldsNothingUpAndGoesOnWaiting(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.loop.Author = limits(w, "")
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindAgent)
	w.create("sto_2", Created{})
	w.reports["plan-review"] = []Report{atLimit(w, 5*time.Hour)}
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item != "sto_1", false })
	w.settle()
	waits := func(when string) {
		t.Helper()
		if it := w.item("sto_2"); len(it.Waiting) != 1 || slices.ContainsFunc(w.store.events, func(e ledger.Event) bool { return e.Operation == OpResumed }) {
			t.Fatalf("%s it does not go on waiting for its agent\n%s", when, w.history("sto_2"))
		}
	}
	waits("at the limit")
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item != "sto_1", a.Item == "sto_1" })
	w.settle()
	waits("behind an item that waits for a place")
	w.loop.Take = w.takes(func(a Action) (bool, bool) { return a.Item == "sto_3", a.Item == "sto_2" })
	w.create("sto_3", Created{})
	w.settle()
	waits("while another moves")
	if it := w.item("sto_3"); it.Step != "plan" {
		t.Fatalf("the new item is held up at %s\n%s", it.Step, w.history("sto_3"))
	}
}

func TestAC3TheOrderIsTheSameWhateverTheNames(t *testing.T) {
	t.Parallel()
	var orders [][]string
	for _, names := range [][]string{nil, {`"story"`, `"zebra"`, `"release"`, `"ant"`, `"first"`, `"y"`, "steps.first", "steps.y",
		`"build"`, `"b"`, "steps.build", "steps.b", `"ready"`, `"a"`, "steps.ready", "steps.a", `"merge"`, `"z"`, "steps.merge", "steps.z",
		`"shape"`, `"w"`, "gates.shape", "gates.w", `"train"`, `"q"`, "queues.train", "queues.q"}} {
		w := newOrder(t, names...)
		w.sixWait()
		applied, state := w.fold()
		var due []string
		for _, a := range Decide(applied, state, w.now()) {
			if a.Works() {
				due = append(due, a.Item)
			}
		}
		if !slices.Equal(due, inOrder) {
			t.Errorf("the ledger gives the order %v and not %v", due, inOrder)
		}
		orders = append(orders, w.oneByOne())
	}
	if len(orders[0]) != 12 || !slices.Equal(orders[0], orders[1]) {
		t.Fatalf("the names change the order:\n%v\n%v", orders[0], orders[1])
	}
}
