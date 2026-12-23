package main

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func placedAs(id, step, title string, since time.Duration, who ...string) engine.Entry {
	e := engine.Entry{ID: id, Step: step, Title: title, Since: *ago(since + time.Second)}
	for _, w := range who {
		e.Runs = append(e.Runs, engine.Working{Who: w})
	}
	return e
}

func TestStatusHasTheCategoriesOfTheWebWithTheDetail(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Views = []engine.View{
		{Kind: engine.InActions, Label: "Actions", Entries: []engine.Entry{{ID: "sto_ask", Step: "agree", Title: "Ask", Asks: "owner", Since: *ago(61 * time.Second)}, {Queue: "press", What: "queue press waits to be started"}}},
		{Kind: engine.InRunning, Label: "Running", Entries: []engine.Entry{placedAs("sto_old", "code", "Old", 3*time.Hour, "coder@nuc"), placedAs("sto_run", "validate", "Run", time.Hour, "reviewer@nuc", "unit@mac")}},
		{Kind: engine.InStopped, Label: "Stopped", Entries: []engine.Entry{placedAs("sto_stop", "blocked", "Stop", 48*time.Hour)}},
		{Kind: engine.InBefore, Name: "inbox", Label: "inbox", Entries: []engine.Entry{placedAs("sto_in", "inbox", "In", time.Minute)}},
		{Kind: engine.InHold, Label: "On hold"},
		{Kind: engine.InStart, Name: "backlog", Label: "backlog", Room: &engine.Intake{Waiting: 1, Limit: 15}, Entries: []engine.Entry{placedAs("sto_wait", "backlog", "Wait", time.Minute)}},
		{Kind: engine.InQueue, Name: "release", Label: "release"},
		{Kind: engine.InQueue, Name: "idle", Label: "idle"},
	}
	s.Person = []host.Line{{Item: "sto_ask", What: "gate approval asks owner", Do: "answer sto_ask approval yes|no REASON"}, {Queue: "press", What: "queue press waits to be started", Do: "start press"},
		{Item: "sto_run", Title: "Run", Step: "code", What: "its result came too late", Do: "seen 7"}}
	s.Orchestrator = []host.Line{{Item: "sto_stop", What: "it is not clear", Do: "move sto_stop STEP"}}
	s.Runs = []host.Line{{Item: "sto_old", What: "the work of the step", Who: "coder@nuc"}, {Item: "sto_run", Gate: "review", Who: "reviewer@nuc"}, {Item: "sto_run", Gate: "unit", Who: "unit@mac"}}
	s.Waits = []host.Line{{Item: "sto_kept", Title: "Kept", What: "the new story waits for the server"}, {Item: "sto_wait", What: "waits for sto_run"}}
	s.Queues = []host.Line{{Queue: "release", What: "queue release holds 0 and starts with 1", Do: "start release"}}
	s.Others = []host.Line{{Item: "sto_old", What: "on commit 0123"}}
	s.Held = []engine.Held{{ID: "sto_in", Raised: engine.Raised{By: "ann", Kind: ledger.KindAgent, At: *ago(2 * time.Hour)}, Said: "shape failed: say who wants it", Awaits: "waits for a change", Declined: "not yet", To: []string{"backlog", "returned"}}}
	s.Waiting = []engine.Waited{{ID: "sto_wait", Raised: *ago(25 * time.Hour), Looked: ago(time.Hour), Answer: "keep"}}
	s.Next = &engine.Next{Stories: []engine.Blocker{{ID: "sto_run", Holds: 3}}, Above: []engine.Above{{ID: "sto_wait", At: *ago(time.Hour), Reason: "the site is down"}}}
	want := `
Actions 2
  sto_ask   agree     owner                   Ask                              1m
    gate approval asks owner
    answer sto_ask approval yes|no REASON
  press                                       queue press waits to be started
    start press

Stopped 1
  sto_stop  blocked                           Stop                             2d
    it is not clear
    move sto_stop STEP

Running 2
  sto_run   validate  reviewer@nuc, unit@mac  Run                              1h
    gate review, gate unit
    holds 3 back
  sto_old   code      coder@nuc               Old                              3h
    on commit 0123

inbox 1
  sto_in    inbox                             In                               1m
    raised 2h ago by ann through an AI client; waits for a change
    shape failed: say who wants it
    its last move was declined: not yet
    move sto_in backlog|returned REASON

backlog 1 of 15
  sto_wait  backlog                           Wait                             1m
    waits for sto_run
    raised 1d ago, looked at 1h ago: keep
    let in above the limit 1h ago: the site is down

release 0
    queue release holds 0 and starts with 1
    start release

only on this machine
  sto_run   code  Run   its result came too late  seen 7
  sto_kept        Kept  the new story waits for the server
`
	text := printed(s)
	_, got, _ := strings.Cut(text, "\n\nActions")
	got, _, _ = strings.Cut("\nActions"+got, "\nmachines\n")
	if got != want {
		t.Errorf("status is\n%s\nand not\n%s", got, want)
	}
}

func TestStatusKeepsTheOrderOfTheViews(t *testing.T) {
	t.Parallel()
	s := busy()
	for _, kind := range []string{engine.InBefore, engine.InStart, engine.InQueue, engine.InWaiting} {
		s.Views = append(s.Views, engine.View{Kind: kind, Name: kind, Label: kind, Entries: []engine.Entry{
			placedAs(kind+"_b", "x", "", time.Minute), placedAs(kind+"_c", "x", "", time.Hour), placedAs(kind+"_a", "x", "", time.Second)}})
	}
	text := printed(s)
	for _, v := range s.Views {
		want := `\n` + v.Kind + ` 3\n  ` + v.Kind + `_b .*\n  ` + v.Kind + `_c .*\n  ` + v.Kind + `_a .*\n`
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("the order of %s is not kept:\n%s", v.Kind, text)
		}
	}
}
