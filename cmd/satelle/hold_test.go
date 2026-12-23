package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
)

func only(lines []host.Line, id string) bool { return len(lines) == 1 && lines[0].Item == id }

func TestAC2StatusShowsThreeLists(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "park = true", "park = true\nfor = \"orchestrator\"")
	person, conductor, held := w.story("A choice", "a text", `category = "substrate"`), w.story("After another", "a text"), w.story("Later", "a text")
	w.ok("move", person, "blocked", "which", "one")
	w.ok("move", conductor, "blocked", "another", "lands", "first")
	w.ok("hold", held, "no", "money")
	s := w.status()
	if !only(s.Person, person) || !only(s.Orchestrator, conductor) || !only(s.OnHold, held) || len(s.Waits) != 0 {
		t.Fatalf("%+v\n%+v\n%+v\n%+v", s.Person, s.Orchestrator, s.OnHold, s.Waits)
	}
	if s.Person[0].Since != nil || s.Orchestrator[0].Since == nil || s.OnHold[0].Since == nil {
		t.Errorf("since when: %+v %+v %+v", s.Person, s.Orchestrator, s.OnHold)
	}
	want := `(?s)\nneeds a person\n  ` + person + ` .*which one.*move ` + person + ` STEP.*\nfor the orchestrator\n  ` + conductor + ` .*another lands first.*move ` + conductor +
		` STEP.*\non hold\n  ` + held + ` .*on hold until it is taken off: no money.*unhold ` + held
	if out := w.ok("status"); !regexp.MustCompile(want).MatchString(out) {
		t.Fatal(out)
	}
}

func TestAC2TheScreenShowsThreeListsAt80By24(t *testing.T) {
	t.Parallel()
	s := busy(3)
	s.Orchestrator = []host.Line{{Item: "sto_a", Title: "After another", Step: "blocked", What: strings.Repeat("another lands first ", 9), Since: ago(time.Hour)}}
	s.OnHold = []host.Line{{Item: "sto_b", Title: "Later", Step: "code", What: strings.Repeat("on hold until it is taken off ", 9), Since: ago(time.Hour)}}
	rows := frame(s, nil, 80, 24)
	text := strings.Join(rows, "\n")
	if len(rows) != 24 || slices.ContainsFunc(rows, func(row string) bool { return cells(row) > 80 }) {
		t.Errorf("it does not fit:\n%s", text)
	}
	if !regexp.MustCompile(`(?s)\nneeds a person 3.*\nfor the orchestrator 1\n  sto_a .* for 1h0m\d+s\non hold 1\n  sto_b .* for 1h0m\d+s\n`).MatchString(text) {
		t.Errorf("the screen is\n%s", text)
	}
}

func TestAC3HoldAndUnholdFromTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id, other := w.story("One", "a text"), w.story("Two", "a text")
	for _, args := range [][]string{{"hold", id}, {"unhold"}, {"hold", id, "--after"}, {"hold", id, "--after", other, "--until", "2030-01-01T10:00", "why"}} {
		if out, err := w.run(args...); err == nil || !strings.Contains(out, "satelle COMMAND") {
			t.Errorf("%v: %v %s", args, err, out)
		}
	}
	w.refused("a hold needs a reason", "hold", id, "--after", other)
	w.refused("there is no item sto_none to wait for", "hold", id, "--after", "sto_none", "why")
	w.refused(`"tomorrow" is not a time such as`, "hold", id, "--until", "tomorrow", "why")
	w.refused("has already passed", "hold", id, "--until", "2026-01-01T10:00", "why")
	w.refused("is not on hold", "unhold", id)
	if out := w.ok("hold", id, "no", "money"); out != id+" is at backlog and is on hold until it is taken off: no money" {
		t.Error(out)
	}
	w.refused("take it off first", "move", id, "blocked", "stop")
	if out := w.ok("unhold", id, "there", "is", "money"); !strings.HasPrefix(out, id+" is at backlog and waits for gate story-shape") {
		t.Error(out)
	}
	at := time.Now().Add(48 * time.Hour).Truncate(time.Minute)
	if out := w.ok("hold", id, "--until", at.Format("2006-01-02T15:04"), "closed"); !strings.HasSuffix(out, "on hold until "+at.UTC().Format(time.RFC3339)+": closed") {
		t.Error(out)
	}
	for did, reason := range map[string]string{"paused": "no money", "unpaused": "there is money"} {
		if list := w.entries(id, did); len(list) == 0 || !strings.Contains(string(list[0].Evidence), reason) {
			t.Errorf("the ledger does not say %s: %+v", did, list)
		}
	}
}

func TestAC4StatusSaysWhatAHoldWaitsForAndSinceWhen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second, third := w.story("One", "a text"), w.story("Two", "a text"), w.story("Three", "a text")
	w.ok("hold", first, "--after", second, "the", "same", "files")
	at := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	w.ok("hold", third, "--until", at.Format(time.RFC3339), "closed")
	out := w.ok("status")
	for _, want := range []string{first + ` .*on hold until ` + second + ` ends, which is at backlog: the same files +for \d+\.?\d*m?s`, third + ` .*on hold until ` + at.Format(time.RFC3339) + `: closed +for \d+\.?\d*m?s`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %q:\n%s", want, out)
		}
	}
	w.ok("move", second, "cancelled", "not", "needed")
	w.serve()
	w.at("cancelled", second)
	w.until("both go on by themselves", func() bool {
		items := w.items()
		return len(w.status().OnHold) == 0 && items[first].Step != "backlog" && items[third].Step != "backlog"
	})
	if went, err := time.Parse(time.RFC3339Nano, w.entries(third, "unpaused")[0].At); err != nil || went.Before(at) {
		t.Error("it went on before its time")
	}
	w.stop()
}

func TestAC5AStoryOnHoldTakesNoPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "items = 4", "items = 1")
	w.write(w.stage+"/pause-plan", "")
	one, two := w.story("One", "a text"), w.story("Two", "a text")
	runs := func(id string) func() bool {
		return func() bool {
			s := w.status()
			return only(s.Runs, id) && s.Runs[0].Step == "plan"
		}
	}
	w.serve()
	w.until("the first is at work", runs(one))
	w.until("the second waits for a place", func() bool { return only(w.status().Places, two) })
	w.ok("hold", one, "the other is urgent")
	w.until("the second has the place", runs(two))
	if s := w.status(); !only(s.OnHold, one) || s.Load[0].Items != 0 {
		t.Errorf("%+v", s)
	}
	w.stop()
}

func TestAC6TheSessionOfAStoryPutOnHoldIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.stage+"/pause-plan", "")
	id := w.story("One", "a text")
	begun := regexp.MustCompile(`(?m)^begin ` + id + ` agy (\d+)$`)
	w.serve()
	w.until("the agent works", func() bool { return begun.MatchString(w.read("notes")) })
	pid, err := strconv.Atoi(begun.FindStringSubmatch(w.read("notes"))[1])
	w.must(err)
	if gone(pid) {
		t.Fatal("the agent does not run")
	}
	w.ok("hold", id, "not now")
	w.until("the agent is gone", func() bool { return gone(pid) })
	if s := w.status(); len(s.Runs) != 0 || w.items()[id].Step != "plan" {
		t.Errorf("%+v", s.Runs)
	}
	w.ok("unhold", id)
	w.until("the agent works again", func() bool { return len(begun.FindAllString(w.read("notes"), -1)) == 2 })
	w.stop()
}
