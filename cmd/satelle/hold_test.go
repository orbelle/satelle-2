package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

func only(lines []host.Line, id string) bool { return len(lines) == 1 && lines[0].Item == id }

func TestStatusShowsThreeLists(t *testing.T) {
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
	want := `(?s)\nActions 1\n  ` + person + ` .*which one.*move ` + person + ` STEP.*\nStopped 1\n  ` + conductor + ` .*another lands first.*move ` + conductor +
		` STEP.*\nOn hold 1\n  ` + held + ` .*on hold until it is taken off: no money.*unhold ` + held
	if out := w.ok("status"); !regexp.MustCompile(want).MatchString(out) {
		t.Fatal(out)
	}
}

func TestAnOpenActionStandsUnderActionsWhileItsStoryIsOnHold(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[machine]\n", orchestrated)
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	passed, unmarked := w.story("One", "a text"), w.story("Two", "a text")
	action := w.ok("ask", passed, file)
	w.ok("ask", unmarked, file)
	w.ok("action", "pass", action, "the account at the printer")
	until := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)
	w.ok("hold", passed, "--until", until, "the shop is closed")
	w.ok("hold", unmarked, "no money")
	const more = `(?:    .*\n)*`
	says := func(want string) {
		t.Helper()
		if out := w.ok("status"); !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %q:\n%s", want, out)
		}
	}
	says(`\nActions 2\n  ` + passed + ` +backlog +operator +One .*\n` + more + `    on hold until ` + until + `: the shop is closed\n` + more +
		`  ` + unmarked + ` +backlog +orchestrator +Two .*\n` + more + `    on hold until it is taken off: no money\n`)
	if out := w.ok("status"); strings.Contains(out, "\nOn hold ") {
		t.Errorf("a story with an open action is under On hold:\n%s", out)
	}
	w.serve()
	lack := w.lackIsListed()
	w.ok("reply", action, "done", "7")
	other := w.story("Part other", part("other", "2", "2"))
	w.at("done", other)
	w.until("the hold without an end is an action too", func() bool {
		return slices.ContainsFunc(w.status().Troubles, func(t engine.Trouble) bool { return slices.Equal(t.Items, []string{unmarked}) })
	})
	says(fmt.Sprintf(`\nActions %d\n(?:  .*\n)*?  %s `, 2+lack, unmarked))
	says(`\nOn hold 1\n  ` + passed + ` +backlog .*One .*\n    on hold until ` + until + `: the shop is closed\n`)
	if n := len(w.entries(passed, "started")); n != 0 {
		t.Errorf("%d works were started for a story on hold", n)
	}
	w.stop()
}

func TestHoldAndUnholdFromTheCommandLine(t *testing.T) {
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

func TestAStoryOnHoldIsCancelledAtTheTerminalOnceItsGateAgrees(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("One", "a text")
	w.ok("hold", id, "no", "money")
	w.write(w.stage+"/verdicts-cancel-review", "failed the cargo is aboard\n")
	cancel := func() {
		t.Helper()
		if out := w.ok("move", id, "cancelled", "not", "needed"); !strings.Contains(out, id+" asks to go to cancelled") {
			t.Error(out)
		}
	}
	cancel()
	w.serve()
	w.until("the move is declined", func() bool { return len(w.entries(id, "declined")) == 1 })
	if s := w.status(); !only(s.OnHold, id) || !regexp.MustCompile(`on hold until it is taken off: no money; its last move was declined: .*the cargo is aboard`).MatchString(s.OnHold[0].What) {
		t.Errorf("%+v", s.OnHold)
	}
	cancel()
	w.at("cancelled", id)
	for _, e := range w.entries(id, "started") {
		var a engine.Action
		w.must(json.Unmarshal(e.Evidence, &a))
		if a.Gate != "cancel-review" {
			t.Errorf("work of the story started: %s", e.Evidence)
		}
	}
	w.stop()
}

func TestStatusSaysWhatAHoldWaitsForAndSinceWhen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second, third := w.story("One", "a text"), w.story("Two", "a text"), w.story("Three", "a text")
	w.ok("hold", first, "--after", second, "the", "same", "files")
	at := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	w.ok("hold", third, "--until", at.Format(time.RFC3339), "closed")
	out := w.ok("status")
	for _, want := range []string{first + ` .*One +\d+s\n    on hold until ` + second + ` ends, which is at backlog: the same files\n`, third + ` .*Three +\d+s\n    on hold until ` + at.Format(time.RFC3339) + `: closed\n`} {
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

func TestAStoryOnHoldTakesNoPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1")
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

func TestTheSessionOfAStoryPutOnHoldIsStopped(t *testing.T) {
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
