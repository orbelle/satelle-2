package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	line = `name = "line"
start = "door"
waits = "yard"
stuck = "aside"

[steps.door]
gates = ["shape", "room"]
pass = "yard"

[steps.yard]
command = "build"
pass = "check"

[steps.check]
command = "build"
pass = "over"

[steps.over]
end = true

[steps.gone]
end = true

[steps.aside]
park = true

[steps.shelf]
park = true
for = "hold"

[[route]]
from = ["*"]
to = "gone"

[[route]]
from = ["*"]
to = "aside"

[[route]]
from = ["*"]
to = "shelf"

[[route]]
from = ["aside"]
to = "@prior"

[gates.shape]
command = "shape"

[gates.room]
command = "room"
room = "7d"

[workflows]
default = "line"

[depends]
tag = "after"
met_by = ["over"]
passes = 5
`
	byRoute = "gates = [\"shape\", \"room\"]\npass = \"yard\"\n"
	asked   = "\n[[route]]\nfrom = [\"door\"]\nto = \"yard\"\ngates = [\"shape\", \"room\"]\n\n"
	full    = "[waiting]\nmin = 1\nmax = 1\nlast = \"1d\"\nwindow = \"1d\"\n\n[depends]"
)

func lineSet(t *testing.T, changes ...string) *Set {
	t.Helper()
	text := line
	for i := 0; i < len(changes); i += 2 {
		if !strings.Contains(text, changes[i]) {
			t.Fatalf("there is no %q", changes[i])
		}
		text = strings.Replace(text, changes[i], changes[i+1], 1)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "line.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return loaded(t, dir)
}

type yard struct {
	*world
	most   int
	above  map[string]string
	asked  []string
	fails  map[string]bool
	shut   string
	places func(Action) bool
}

func newYard(t *testing.T, most int, changes ...string) *yard {
	t.Helper()
	y := &yard{world: newWorld(t, lineSet(t, changes...)), most: most, above: map[string]string{}, fails: map[string]bool{}}
	run := fake(y.run)
	y.loop.Runners = map[Kind]Runner{KindCommand: run, KindCold: run}
	y.places = func(a Action) bool { return a.Step == "door" }
	y.loop.Take = y.takes(func(a Action) (bool, bool) { return y.places(a), false })
	return y
}

func (y *yard) run(_ context.Context, a Action) Report {
	y.mu.Lock()
	defer y.mu.Unlock()
	r := Report{Verdict: Passed, Session: "ses-" + a.Item + a.Gate + fmt.Sprint(a.Attempt), Family: "second"}
	if a.Gate == "shape" && y.fails[a.Item] {
		r.Verdict, r.Reason = Failed, "it has no criteria"
	}
	if a.Gate != "room" {
		return r
	}
	y.asked = append(y.asked, a.Item)
	switch n := len(a.Backlog.Ready) + len(a.Backlog.Dependent); {
	case y.above[a.Item] != "":
		r.Answer, r.Reason = RoomAbove, y.above[a.Item]
	case n >= y.most || a.Item == y.shut:
		r.Verdict, r.Reason = Failed, fmt.Sprintf("%d of %d wait", n, y.most)
	default:
		r.Answer, r.Reason = RoomFree, fmt.Sprintf("%d of %d wait", n, y.most)
	}
	return r
}

func (y *yard) raise(id string, tags ...string) {
	y.t.Helper()
	y.create(id, Created{Title: "title of " + id, Tags: tags})
	y.pass(time.Minute)
	y.settle()
}

func (y *yard) letIn(id string, tags ...string) {
	y.t.Helper()
	most := y.most
	y.most = 1000
	y.raise(id, tags...)
	y.most = most
	y.at(id, "yard")
}

func (y *yard) only(ids ...string) {
	y.places = func(a Action) bool { return a.Step == "door" || slices.Contains(ids, a.Item) }
	y.settle()
	y.places = func(a Action) bool { return a.Step == "door" }
}

func (y *yard) once(id string) {
	was := y.places
	y.places = func(a Action) bool { return a.Item == id && a.Step == "yard" }
	y.settle()
	y.places = was
	y.at(id, "check")
}

func (y *yard) next() *Next {
	y.t.Helper()
	applied, state := y.fold()
	return WhatNext(applied, state, y.now())
}

func (y *yard) facts() (last Backlog) {
	y.t.Helper()
	for _, e := range y.store.events {
		var a Action
		if e.Operation == OpStarted {
			y.must(json.Unmarshal([]byte(e.Evidence), &a))
			if a.Backlog != nil {
				last = *a.Backlog
			}
		}
	}
	return last
}

func (y *yard) order() (ids []string) {
	y.t.Helper()
	due, err := y.book.Due()
	y.must(err)
	for _, a := range due {
		if a.Works() && !slices.Contains(ids, a.Item) {
			ids = append(ids, a.Item)
		}
	}
	return ids
}

func (y *yard) same(what string, got, want any) {
	y.t.Helper()
	if !reflect.DeepEqual(got, want) {
		y.t.Fatalf("%s: %v, and not %v", what, got, want)
	}
}

func of(ids ...string) []string { return ids }

func TestAC1ARoomGateIsGivenTheFacts(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	y.letIn("old")
	y.only("old")
	y.at("old", "over")
	y.pass(8 * day)
	y.letIn("done")
	y.only("done")
	y.letIn("root")
	y.letIn("mid", "after:root")
	y.letIn("leaf", "after:mid", "after:root")
	y.letIn("kept")
	y.must(y.book.Pause("kept", "", time.Time{}, "no money", orchestrator))
	y.letIn("shelved")
	y.must(y.book.Move("shelved", "shelf", "", "later", owner))
	y.letIn("halted", "after:root")
	y.must(y.book.Move("halted", "aside", "", "stop", owner))
	y.raise("last")
	y.same("the facts", y.facts(), Backlog{Ready: of("root"), Dependent: of("mid", "leaf"), OnHold: of("kept", "shelved"), Stopped: of("halted"),
		Finished: of("done"), HoldsBack: map[string]int{"root": 3, "mid": 1}})

	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$SATELLE_READY/$SATELLE_DEPENDENT/$SATELLE_ON_HOLD/$SATELLE_STOPPED/$SATELLE_FINISHED/$SATELLE_HOLDS_BACK\"\necho above > \"$SATELLE_ANSWER\"\n"
	y.must(writeScript(filepath.Join(dir, "room"), []byte(script)))
	here := func(string) string { return dir }
	facts := y.facts()
	r := Commands{Scripts: here, Work: here}.Run(t.Context(), Action{Command: "room", Backlog: &facts})
	if r.Verdict != Passed || r.Answer != RoomAbove || r.Reason != "root/mid leaf/kept shelved/halted/done/mid=1 root=3" {
		t.Errorf("%+v", r)
	}
}

func TestAC1ARoomGateThatCannotWorkIsRefused(t *testing.T) {
	t.Parallel()
	gates, route := `gates = ["shape", "room"]`, []string{byRoute, "", "[[route]]", asked + "[[route]]"}
	for want, changes := range map[string][]string{
		"stands alone and last in gates":                         {gates, `gates = ["room", "shape"]`},
		"step door: a gate with room stands alone":               {gates, `gates = [["shape", "room"]]`},
		"needs names a gate with room":                           {gates, "gates = [\"shape\"]\nneeds = [\"room\"]"},
		"is not a step that leads by its pass":                   {"pass = \"check\"", "pass = \"check\"\ngates = [\"room\"]"},
		"step door: it has a gate with room, and is not a step":  {`pass = "yard"`, `pass = "aside"`, "[[route]]", asked + "[[route]]"},
		"no limit and no queue":                                  {`pass = "yard"`, "pass = \"yard\"\nlimit = \"1h\""},
		"neither a command nor a cold reader with one agent":     {"command = \"room\"", "person = \"ann\""},
		"gate room: it has room, and is neither a command nor a": {"command = \"room\"", "review = \"room\"\nagents = [\"a\", \"b\"]\ncombine = \"any\""},
		"from named steps before":                                append(route, "from = [\"door\"]", "from = [\"*\"]"),
		"depends: passes is 0":                                   {"passes = 5", "passes = 0"},
		"workflows: urgent is 0":                                 {"waits =", "urgent = true\nwaits ="},
		"workflows: urgent is -1":                                {"default =", "urgent = -1\ndefault ="},
		"workflows: urgent is 0, and":                            {"[depends]", "[[workflows.rule]]\ntag = \"now\"\nworkflow = \"line\"\nurgent = true\n\n[depends]"},
	} {
		if _, err := Check(lineSet(t, changes...)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	for _, changes := range [][]string{nil, route, {"command = \"room\"", "review = \"room\"\nagents = [\"a\"]"}} {
		if _, err := Check(lineSet(t, changes...)); err != nil {
			t.Error(err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.toml"), []byte("urgent = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "gives it no name") {
		t.Error(err)
	}
}

func TestAC1WhereARoomGateJudgesTheTableDoesNot(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{"without the table": "[depends]", "with a full one": full} {
		t.Run(name, func(t *testing.T) {
			y := newYard(t, 3, "[depends]", table)
			for _, id := range of("a", "b", "c") {
				y.raise(id)
				y.at(id, "yard")
			}
			y.raise("d")
			y.at("d", "door")
			y = newYard(t, 3, "[depends]", table, byRoute, "", "[[route]]", asked+"[[route]]")
			for _, id := range of("a", "b", "c", "d") {
				y.raise(id)
				y.must(y.book.Move(id, "yard", "", "agreed", owner))
				y.settle()
			}
			y.at("c", "yard")
			y.at("d", "door")
		})
	}
	y := newYard(t, 3, "[depends]", full, "room = \"7d\"", "room = \"7d\"\nwhen = { tag = \"judged\" }")
	y.raise("a")
	y.raise("b")
	y.at("a", "yard")
	y.at("b", "door")
	if got := y.due(KindWait, "b")[0].Reason; !strings.HasPrefix(got, "no place at yard: waiting to start: 1, limit: 1") {
		t.Error(got)
	}
}

func TestAC2APlaceGoesToWhatHoldsTheMostBack(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	y.letIn("free")
	y.letIn("some")
	y.letIn("most")
	y.letIn("s1", "after:some")
	y.letIn("m1", "after:most")
	y.letIn("m2", "after:m1")
	y.letIn("m3", "after:m2")
	y.same("the order", y.order(), of("most", "some", "free"))

	y.only("free")
	y.at("free", "over")
	y.letIn("begun")
	y.once("begun")
	y.at("begun", "check")
	y.same("what has begun is first", y.order(), of("begun", "most", "some"))

	y.letIn("x", "after:y")
	y.letIn("y", "after:x")
	y.letIn("z", "after:x")
	if n := y.next(); !slices.ContainsFunc(n.Stories, func(b Blocker) bool { return b.ID == "x" && b.Holds == 2 }) {
		t.Errorf("a circle: %+v", n.Stories)
	}
	applied, state := y.fold()
	if n := deciding(applied, state, y.now()).holds(&Item{ID: "tsk", Carries: []Carried{{Item: "some"}, {Item: "most"}}}); n != 4 {
		t.Errorf("a task holds back %d", n)
	}
}

func TestAC2NoStoryIsPassedOverWithoutEnd(t *testing.T) {
	t.Parallel()
	for _, passes := range []int{5, 2} {
		y := newYard(t, 1000, "passes = 5", fmt.Sprintf("passes = %d", passes))
		y.letIn("free")
		for n := range 12 {
			id := fmt.Sprintf("big%02d", n)
			y.letIn(id)
			y.letIn("of-"+id, "after:"+id)
		}
		started := 0
		for ; started < 12; started++ {
			first := y.order()[0]
			if first == "free" {
				break
			}
			y.once(first)
			y.must(y.book.Move(first, "gone", "", "out of the way", owner))
			if started == 0 {
				next := lineSet(t, "passes = 5", fmt.Sprintf("passes = %d", passes))
				next.Source = "bbb"
				y.applies(next)
				y.settle()
				y.same("changes of version", y.adoptions("free"), 1)
			}
		}
		y.same("times that it was passed over", started, passes)
		y.only("free")
		if it := y.item("free"); it.Step != "over" || it.PassedOver != 0 {
			t.Errorf("%s, passed over %d", it.Step, it.PassedOver)
		}
	}
}

func TestAC2WithoutTheNumberTheLongestWaitIsFirst(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000, "passes = 5\n", "")
	y.letIn("free")
	y.letIn("later")
	y.letIn("root")
	y.letIn("leaf", "after:root")
	y.same("the order", y.order(), of("free", "later", "root"))
	y.once("root")
	if n := y.item("free").PassedOver; n != 0 {
		t.Errorf("passed over %d", n)
	}
	if n := y.next(); len(n.Stories) != 1 || n.Stories[0].ID != "root" || n.Stories[0].Holds != 1 {
		t.Errorf("%+v", n.Stories)
	}
}

func TestAC3WhatIsStoppedOrNeedsAPersonStandsFirst(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000, "[steps.over]", "[steps.ask]\nperson = \"ann\"\npass = \"over\"\n\n[steps.over]", "command = \"build\"\npass = \"over\"", "command = \"build\"\npass = \"ask\"")
	y.letIn("busy")
	entered := y.item("busy").Entered
	y.letIn("halted")
	y.letIn("asked")
	y.letIn("b1", "after:busy")
	y.letIn("b2", "after:b1")
	y.letIn("b3", "after:b2")
	y.letIn("h1", "after:halted")
	y.letIn("a1", "after:asked")
	y.letIn("a2", "after:asked")
	y.only("asked")
	y.must(y.book.Move("halted", "aside", "", "stop", owner))
	var got []string
	stories := y.next().Stories
	for _, b := range stories {
		got = append(got, fmt.Sprintf("%s %s %d %t", b.ID, b.Step, b.Holds, b.Stopped))
	}
	y.same("what to finish next", got, of("asked ask 2 true", "halted aside 1 true", "busy yard 3 false", "b1 yard 2 false", "b2 yard 1 false"))
	if b := stories[2]; !b.Since.Equal(entered) || b.Title != "title of busy" {
		t.Errorf("%+v", b)
	}
}

func TestAC6TheFirstApprovedOneGoesOnWhenThereIsRoom(t *testing.T) {
	t.Parallel()
	for name, changes := range map[string][]string{"by a pass": nil, "by a route": {byRoute, "", "[[route]]", asked + "[[route]]"}} {
		t.Run(name, func(t *testing.T) {
			y := newYard(t, 1, changes...)
			raise := func(id string, tags ...string) {
				y.raise(id, tags...)
				if changes != nil {
					y.must(y.book.Move(id, "yard", "", "agreed", owner))
					y.settle()
				}
			}
			raise("first")
			for _, id := range of("one", "two", "three", "four") {
				raise(id)
				y.at(id, "door")
			}
			full := y.next().Full
			if full == nil || full.Step != "yard" || full.Gate != "room" || full.Reason != "1 of 1 wait" || !slices.Equal(full.Waits, of("one", "two", "three", "four")) {
				t.Fatalf("%+v", full)
			}
			if got := y.held("one").Awaits; got != "waits for room at yard: 1 of 1 wait" {
				t.Errorf("it %s", got)
			}
			y.only("first")
			y.at("one", "yard")
			y.at("two", "door")
			y.must(y.book.Order(of("one", "four", "three"), orchestrator))
			y.only("one")
			y.at("four", "yard")
			y.only("four")
			y.at("three", "yard")
			y.at("two", "door")
			y.only("three")
			y.at("two", "yard")
			if n := y.next(); n.Full != nil || n.Ready != 1 {
				t.Errorf("%+v", n)
			}
		})
	}
}

func TestAC6WhoMayOrderAndWhat(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	_, err := y.book.Apply(allows(lineSet(t), "aaa", "yard"), owner)
	y.must(err)
	for _, id := range of("ended", "begun", "parked", "kept", "waits") {
		y.letIn(id)
	}
	y.once("begun")
	y.must(y.book.Move("ended", "gone", "", "no", owner))
	y.must(y.book.Move("parked", "aside", "", "stop", owner))
	y.must(y.book.Pause("kept", "", time.Time{}, "later", orchestrator))
	y.try("tried", allows(lineSet(t), "bbb", "yard"), Created{})
	y.settle()
	y.most = 0
	y.raise("before")
	y.at("before", "door")
	all := of("tried", "kept", "parked", "begun", "waits", "before")
	y.must(y.book.Order(all, orchestrator))
	y.same("the order", y.next().Order, all)

	y.refused(y.book.Order(of("waits"), bystander), "is neither: ask one of them for it")
	y.refused(y.book.Order(of("ended"), orchestrator), "ended ended at gone, and only an open story is put in order: leave it out")
	y.refused(y.book.Order(of("waits", "waits"), orchestrator), "waits is named twice: name it once, at the place that it should have")
	y.refused(y.book.Order(of("none"), orchestrator), "there is no item none: satelle story ls lists the stories")
	y.same("the order after what was refused", y.next().Order, all)
}

func TestTheNextFreePlaceGoesToTheFirstStoryInTheOrder(t *testing.T) {
	t.Parallel()
	rule := of("[depends]", "[[workflows.rule]]\ntag = \"now\"\nworkflow = \"line\"\nurgent = true\n\n[depends]", "default =", "urgent = 1\ndefault =")
	for name, c := range map[string]struct {
		changes, first []string
	}{
		"with a trial":                         {rule, of("tried", "plain")},
		"where stories wait at the first step": {append(of("start = \"door\"\nwaits = \"yard\"", "start = \"yard\"", ", \"room\"]", "]"), rule...), of("plain")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			y := newYard(t, 1000, c.changes...)
			_, err := y.book.Apply(allows(lineSet(t, c.changes...), "aaa", "yard"), owner)
			y.must(err)
			y.letIn("runs")
			y.must(y.book.Do(y.due(KindCommand, "runs")[0], satelle, "another"))
			y.letIn("big")
			y.letIn("waits", "after:big")
			y.letIn("begun")
			y.once("begun")
			y.letIn("plain")
			y.letIn("hot", "now")
			trial := c.first[:len(c.first)-1]
			for _, id := range trial {
				y.try(id, allows(lineSet(t, c.changes...), "bbb", "yard"), Created{})
				y.settle()
				y.at(id, "yard")
			}
			y.same("without an order", y.order(), slices.Concat(of("hot", "begun", "big", "plain"), trial))

			y.must(y.book.Order(c.first, orchestrator))
			y.same("with an order", y.order(), slices.Concat(c.first, of("hot", "begun", "big")))
			y.once("plain")
			y.same("at its next step", y.order(), slices.Concat(c.first, of("hot", "begun", "big")))
			if it := y.item("runs"); len(it.Open) != 1 || it.Step != "yard" {
				t.Errorf("what ran was stopped: %+v", it.Open)
			}

			y.must(y.book.Order(of("big"), orchestrator))
			y.same("with a new order", y.order(), slices.Concat(of("big", "hot", "begun", "plain"), trial))
		})
	}
}

func TestAStoryLeavesTheOrderWhenItEnds(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000, "[gates.shape]", "[[route]]\nfrom = [\"gone\"]\nto = \"yard\"\n\n[gates.shape]")
	for _, id := range of("a", "b", "c") {
		y.letIn(id)
	}
	y.must(y.book.Order(of("c", "b"), orchestrator))
	y.same("in the order", y.next().Order, of("c", "b"))
	y.must(y.book.Move("c", "gone", "", "no", owner))
	y.same("in the order once one has ended", y.next().Order, of("b"))
	y.pass(time.Minute)
	y.must(y.book.Move("c", "yard", "", "wanted after all", owner))
	y.settle()
	y.at("c", "yard")
	y.same("in the order once it is taken up again", y.next().Order, of("b"))
	y.same("who is next", y.order(), of("b", "a", "c"))
}

func TestAPlaceThatTheFirstInTheOrderCannotUseGoesToOtherWork(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	for _, id := range of("free", "second", "first") {
		y.letIn(id)
	}
	y.must(y.book.Order(of("first", "second"), orchestrator))
	before := len(y.starts())
	y.loop.Take = y.takes(func(a Action) (bool, bool) {
		if a.Item == "first" {
			return false, false
		}
		return y.onePlace(a)
	})
	y.settle()
	y.same("who got the place", slices.Compact(y.starts()[before:]), of("second", "free"))
	y.at("first", "yard")
}

func TestAC6AStoryThatAskedForNoMoveHoldsNobodyUp(t *testing.T) {
	t.Parallel()
	y := newYard(t, 2, byRoute, "", "[[route]]", asked+"[[route]]", "from = [\"*\"]\nto = \"gone\"", "from = [\"*\"]\nto = \"gone\"\ngates = [\"slow\"]",
		"[gates.room]", "[gates.slow]\nperson = \"ann\"\n\n[gates.room]")
	y.raise("silent")
	y.raise("leaving")
	y.must(y.book.Move("leaving", "gone", "", "no", owner))
	y.settle()
	y.raise("later")
	y.must(y.book.Move("later", "yard", "", "agreed", owner))
	y.settle()
	y.at("silent", "door")
	y.at("leaving", "door")
	y.at("later", "yard")

	y = newYard(t, 1)
	y.fails["bad"] = true
	y.raise("bad")
	y.raise("good")
	y.at("bad", "door")
	y.at("good", "yard")
}

func TestAC6AStoryInTheLineCanBeMovedAndRevised(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1, byRoute, "", "[[route]]", asked+"[[route]]")
	for _, id := range of("in", "a", "b") {
		y.raise(id)
		y.must(y.book.Move(id, "yard", "", "agreed", owner))
		y.settle()
	}
	y.refused(y.book.Move("a", "yard", "", "again", owner), "is already being judged")
	y.must(y.book.Reword("a", Created{Title: "another"}, owner))
	if it := y.item("a"); it.Request != nil || it.Title != "another" {
		t.Fatalf("%+v", it.Request)
	}
	y.settle()
	y.must(y.book.Move("b", "gone", "", "not wanted", owner))
	y.at("b", "gone")
	y.only("in")
	y.at("a", "door")
	y.must(y.book.Move("a", "yard", "", "agreed again", owner))
	y.settle()
	y.at("a", "yard")
}

func TestAC6WithoutAStepBeforeAStoryIsRefused(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1, "start = \"door\"\nwaits = \"yard\"", "start = \"yard\"", "gates = [\"shape\", \"room\"]", "gates = [\"shape\"]", "[depends]", full)
	y.create("a", Created{})
	y.refused(y.book.Create("b", Created{}, owner), "no new story is taken: waiting to start: 1, limit: 1")
}

func TestAC7TheGateIsAskedAgainOnlyWhenTheFactsChange(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1)
	y.raise("in")
	y.raise("a")
	y.settle()
	y.same("asked", y.asked, of("in", "a"))
	y.waits("a", "there is no room at yard: 1 of 1 wait")
	y.pass(6 * day)
	y.settle()
	runners, take := y.loop.Runners, y.loop.Take
	y.open("host-2")
	y.loop.Runners, y.loop.Take = runners, take
	y.settle()
	y.same("asked on the same facts", y.asked, of("in", "a"))
	y.only("in")
	y.at("in", "over")
	y.at("a", "yard")
	y.same("asked after a finish", y.asked, of("in", "a", "a"))

	y.raise("b")
	y.at("b", "door")
	n := len(y.asked)
	y.pass(7 * day)
	y.settle()
	y.same("asked when what finished is too long ago", len(y.asked), n+1)
}

func TestAC7AStoryInTheBacklogIsNotPutOut(t *testing.T) {
	t.Parallel()
	y := newYard(t, 3)
	for _, id := range of("a", "b", "c") {
		y.raise(id)
	}
	y.most = 0
	y.raise("d")
	y.at("d", "door")
	y.must(y.book.Move("a", "aside", "", "stop", owner))
	y.settle()
	y.must(y.book.Move("a", Prior, "", "go on", owner))
	y.settle()
	for _, id := range of("a", "b", "c") {
		y.at(id, "yard")
	}
	y.same("who was asked first", y.asked[:4], of("a", "b", "c", "d"))
	if slices.ContainsFunc(y.asked[3:], func(id string) bool { return id != "d" }) {
		t.Errorf("a story that was let in is judged again: %v", y.asked)
	}
}

func TestAC8TheOneThatFreesTheMostIsFirstAndRoomFollows(t *testing.T) {
	t.Parallel()
	y := newYard(t, 5)
	y.raise("free")
	y.raise("root")
	y.raise("mid", "after:root")
	y.raise("leaf", "after:mid")
	y.raise("tip", "after:leaf")
	y.raise("outside")
	y.at("outside", "door")
	if n := y.next(); n.Ready != 2 || n.Dependent != 3 || n.Full == nil {
		t.Fatalf("%+v", n)
	}
	before := len(y.starts())
	y.loop.Take = y.takes(y.onePlace)
	y.settle()
	var began []string
	for _, id := range y.starts()[before:] {
		if !slices.Contains(began, id) {
			began = append(began, id)
		}
	}
	y.same("the first is", began[0], "root")
	y.at("outside", "over")
	if at := slices.Index(began, "outside"); at < 1 {
		t.Errorf("room did not follow: %v", began)
	}
	y.at("tip", "over")
}

func TestAC9AGateLetsAStoryInAboveTheLimitWithItsReason(t *testing.T) {
	t.Parallel()
	for name, changes := range map[string][]string{"a script": nil, "a review": {"command = \"room\"", "review = \"room\"\nagents = [\"judge\"]"}} {
		t.Run(name, func(t *testing.T) {
			y := newYard(t, 1, append(changes, "from = [\"*\"]\nto = \"gone\"", "from = [\"*\"]\nto = \"gone\"\n\n[[route]]\nfrom = [\"yard\"]\nto = \"door\"")...)
			y.above["b"] = "the site is down"
			y.raise("in")
			y.raise("a")
			y.raise("b")
			y.at("a", "door")
			y.at("b", "yard")
			above := y.next().Above
			if len(above) != 1 || above[0].ID != "b" || above[0].Reason != "the site is down" || above[0].Step != "yard" || above[0].At.IsZero() {
				t.Fatalf("%+v", above)
			}
			if h := y.history("b"); !strings.Contains(h, `"Answer":"above"`) || !strings.Contains(y.item("b").Last.Reason, "room passed: the site is down") {
				t.Errorf("the ledger has not the reason:\n%s", h)
			}
			y.above = map[string]string{}
			y.must(y.book.Move("b", "door", "", "back", owner))
			y.settle()
			y.at("b", "door")
			if above := y.next().Above; len(above) != 0 {
				t.Errorf("%+v", above)
			}
		})
	}
	for name, change := range map[string]string{
		"a route without the gate":   "[[route]]\nfrom = [\"door\"]\nto = \"yard\"\n\n",
		"a gate that a rule skips":   "[[route]]\nfrom = [\"door\"]\nto = \"yard\"\ngates = [\"room\"]\n\n",
		"the same gate and its room": "",
	} {
		t.Run("not again by "+name, func(t *testing.T) {
			back := "[[route]]\nfrom = [\"yard\"]\nto = \"door\"\n\n"
			changes := of("[gates.shape]", back+change+"[gates.shape]")
			if strings.Contains(change, "room") {
				changes = append(changes, "room = \"7d\"", "room = \"7d\"\nwhen = { tag = \"judged\" }")
			}
			y := newYard(t, 1, changes...)
			y.above["b"] = "the site is down"
			y.raise("in", "judged")
			y.raise("b", "judged")
			if above := y.next().Above; len(above) != 1 {
				t.Fatalf("%+v", above)
			}
			y.fails["b"] = true
			y.places = func(Action) bool { return false }
			y.must(y.book.Move("b", "door", "", "back", owner))
			y.settle()
			y.at("b", "door")
			y.above = map[string]string{}
			if change != "" {
				if strings.Contains(change, "room") {
					y.must(y.book.Describe("b", "", nil, owner))
				}
				y.must(y.book.Move("b", "yard", "", "in", owner))
			} else {
				y.most, y.fails = 1000, map[string]bool{}
				y.places = func(a Action) bool { return a.Step == "door" }
			}
			y.settle()
			y.at("b", "yard")
			if above := y.next().Above; len(above) != 0 {
				t.Errorf("%+v", above)
			}
		})
	}
	y := newYard(t, 1)
	y.loop.Runners[KindCommand] = fake(func(_ context.Context, a Action) Report {
		if a.Gate == "room" {
			return Report{Verdict: Passed, Answer: "perhaps", Reason: "who knows"}
		}
		return Report{Verdict: Passed}
	})
	y.raise("a")
	y.at("a", "aside")
	if r := y.item("a").Results["room#0"]; r.Verdict != Cannot || !strings.Contains(r.Reason, `"perhaps"`) || !strings.Contains(r.Reason, "who knows") {
		t.Errorf("%+v", r)
	}
}

func TestAC10AnUrgentStoryTakesTheNextPlace(t *testing.T) {
	t.Parallel()
	rule := "[[workflows.rule]]\ntag = \"now\"\nworkflow = \"line\"\nurgent = true\n\n[depends]"
	for name, changes := range map[string][]string{
		"by a rule":     {"[depends]", rule},
		"without waits": {"[depends]", rule, "start = \"door\"\nwaits = \"yard\"", "start = \"yard\"", ", \"room\"]", "]"},
	} {
		t.Run(name, func(t *testing.T) {
			y := newYard(t, 1000, append(changes, "default =", "urgent = 1\ndefault =")...)
			y.letIn("big")
			y.letIn("waits", "after:big")
			y.letIn("begun")
			y.once("begun")
			y.letIn("hot", "now")
			y.same("the order", y.order(), of("hot", "begun", "big"))
			y.once("hot")
			y.at("hot", "check")
			y.same("the order at its second step", y.order(), of("hot", "begun", "big"))

			applied, state := y.fold()
			d := deciding(applied, state, y.now())
			if !d.isUrgent(&Item{Carries: []Carried{{Item: "hot"}}}) || d.isUrgent(&Item{Carries: []Carried{{Item: "big"}}}) {
				t.Error("a task is not as urgent as what it carries")
			}
		})
	}
	y := newYard(t, 1000, "stuck = \"aside\"", "stuck = \"aside\"\nurgent = true", "default =", "urgent = 9\ndefault =")
	y.letIn("a")
	if applied, state := y.fold(); !applied.Urgent(state, y.now(), "a") {
		t.Error("the mark of the workflow does not count")
	}

	y = newYard(t, 1000, "[depends]", rule, "default =", "urgent = 1\ndefault =")
	y.letIn("runs")
	y.letIn("next")
	y.must(y.book.Do(y.due(KindCommand, "runs")[0], satelle, "another"))
	y.letIn("hot", "now")
	y.only("hot")
	y.at("hot", "over")
	if it := y.item("runs"); len(it.Open) != 1 || it.Step != "yard" {
		t.Errorf("what ran was stopped: %+v", it.Open)
	}
}

func TestAC10OnlySoManyAreUrgentAtOnce(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000, "[depends]", "[[workflows.rule]]\ntag = \"now\"\nworkflow = \"line\"\nurgent = true\n\n[depends]", "default =", "urgent = 1\ndefault =")
	y.letIn("free")
	y.letIn("kept", "now")
	y.must(y.book.Pause("kept", "", time.Time{}, "later", orchestrator))
	y.letIn("halted", "now")
	y.must(y.book.Move("halted", "aside", "", "stop", owner))
	y.letIn("bound", "now", "after:free")
	y.shut = "outside"
	y.raise("outside", "now")
	y.at("outside", "door")
	y.letIn("one", "now")
	y.letIn("two", "now")
	applied, state := y.fold()
	var urgent []string
	for _, id := range state.Order {
		if applied.Urgent(state, y.now(), id) {
			urgent = append(urgent, id)
		}
	}
	y.same("urgent", urgent, of("one"))
	y.same("the order", slices.DeleteFunc(y.order(), func(id string) bool { return id == "outside" }), of("one", "free", "two"))
	y.only("one")
	y.same("the next is urgent", y.order()[0], "two")
}

func TestAC6ATrialHoldsNobodyUp(t *testing.T) {
	t.Parallel()
	changes := of("waits =", "urgent = true\nwaits =", "default =", "urgent = 1\ndefault =")
	y := newYard(t, 1)
	_, err := y.book.Apply(allows(lineSet(t, changes...), "aaa", "yard"), owner)
	y.must(err)
	y.shut = "tried"
	y.letIn("in")
	y.places = func(a Action) bool { return a.Gate == "shape" }
	y.try("tried", allows(lineSet(t, changes...), "bbb", "yard"), Created{})
	y.raise("a")
	y.places = func(a Action) bool { return a.Step == "door" }
	y.settle()
	n := y.next()
	if n.Full == nil {
		t.Fatalf("%+v", n)
	}
	y.same("the line", n.Full.Waits, of("a"))
	y.same("the reason", n.Full.Reason, "1 of 1 wait")
	y.same("asked", y.asked, of("in", "a", "tried"))
	applied, state := y.fold()
	if !applied.Urgent(state, y.now(), "in") || applied.Urgent(state, y.now(), "tried") {
		t.Error("a trial is urgent, or takes the place of one that is")
	}
	y.must(y.book.Move("tried", "aside", "", "stop", owner))
	y.only("in")
	y.at("a", "yard")
	y.same("stopped", y.facts().Stopped, []string(nil))

	y = newYard(t, 1000)
	_, err = y.book.Apply(allows(lineSet(t), "aaa", "yard"), owner)
	y.must(err)
	y.letIn("older")
	y.letIn("root")
	y.try("tried", allows(lineSet(t), "bbb", "yard"), Created{Tags: of("after:root")})
	y.settle()
	y.same("the order", y.order(), of("older", "root"))
	y.raise("last")
	y.same("held back", y.facts().HoldsBack, map[string]int(nil))
	y.same("to finish next", y.next().Stories, []Blocker(nil))
	y.letIn("real", "after:root")
	y.same("the order with a story", y.order()[0], "root")
	y.same("held back by a story", y.next().Stories[0].Holds, 1)
}

func TestAC18HoldsBackCountsStoriesAndTasks(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	y.letIn("root")
	y.letIn("mid", "after:root")
	y.letIn("leaf", "after:mid")
	y.letIn("alone")
	y.letIn("over", "after:alone")
	y.must(y.book.Move("over", "gone", "", "no", bystander))
	applied, state := y.fold()
	task := state.Items["leaf"]
	y.same("held back", HoldsBack(applied, state), map[string]int{"root": 2, "mid": 1})
	task.Carries = []Carried{{Item: "root"}}
	y.same("held back by what a task carries", HoldsBack(applied, state)["leaf"], 1)
}

func TestWhatIsAheadNamesTheItemsThatAreNotMet(t *testing.T) {
	t.Parallel()
	y := newYard(t, 1000)
	for _, id := range []string{"met", "open", "dropped"} {
		y.letIn(id)
	}
	y.must(y.book.Move("dropped", "gone", "", "no", bystander))
	y.letIn("waits", "after:met", "after:open", "after:dropped", "after:nowhere", "after:open", "other:open")
	y.letIn("free", "after:met")
	applied, state := y.fold()
	state.Items["met"].Step, state.Items["met"].Ended = "over", true
	ahead := func(id string) []string {
		_, on := Ahead(applied, state, y.now(), id)
		return on
	}
	y.same("of four, those not met", ahead("waits"), of("open", "dropped", "nowhere"))
	y.same("of one that is met", ahead("free"), []string(nil))
	state.Items["waits"].Began = y.now()
	y.same("once the work began", ahead("waits"), []string(nil))
	state.Items["waits"].Began = time.Time{}
	applied.Sets[applied.Current].Depends.Tag = ""
	y.same("with no such tag", ahead("waits"), []string(nil))
	state.Items["free"].Task = "tsk"
	if says, _ := Ahead(applied, state, y.now(), "free"); says != "waits for tsk, which carries it" {
		t.Errorf("what a task carries says %q", says)
	}
	if says, on := Ahead(applied, state, y.now(), "dropped"); says != "" || on != nil {
		t.Errorf("what has ended waits for %q %v", says, on)
	}
}

func TestABacklogAtTheLimitOfItsTableNamesWhoWaitsToGetIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, holding(t, "factory.toml", "[depends]", tight, "delivery.toml", inbox, strings.Replace(inbox, "\n\n", "\npass = \"backlog\"\n\n", 1)))
	w.exits("integration", 1)
	full := func() *Full {
		applied, state := w.fold()
		return WhatNext(applied, state, w.now()).Full
	}
	w.create("sto_1", Created{Tags: []string{"after:sto_9"}})
	w.settle()
	w.at("sto_1", "backlog")
	if got := full(); got != nil {
		t.Errorf("with nobody waiting to get in: %+v", got)
	}
	w.create("sto_2", Created{})
	w.create("sto_3", Created{})
	w.settle()
	got := full()
	if got == nil || !slices.Equal(got.Waits, of("sto_2", "sto_3")) || got.String() != "backlog is full: waiting to start: 1, limit: 1, finished in the last 24h0m0s: 0" {
		t.Fatalf("with two that wait: %v", got)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	if got := full(); got != nil {
		t.Errorf("once a place is free: %+v", got)
	}
}
