package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
)

func raiseFile(t *testing.T, f *factory.Factory, actor, name string, args ...string) (string, string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(filepath.Dir(f.Dir)), "stories", name+".md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "+++\ntitle = \"" + name + "\"\n+++\n## Description\n" + name + "\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	g := globals{dir: f.Dir, actor: actor}
	var out string
	errOut, err := stderr(t, func() error {
		var err error
		out, err = stdout(t, func() error {
			return storyCommand(context.Background(), append(append([]string{"new"}, args...), path), g)
		})
		return err
	})
	if err != nil {
		t.Fatalf("story new %s as %s: %v", name, actor, err)
	}
	return strings.Fields(out)[0], errOut
}

func TestRaisingNeverQueuesAC1EveryPrincipalsStoryWaitsUnconfirmedAndIsNotClaimed(t *testing.T) {
	f := confirmingRepo(t)
	for _, by := range []string{"carol", "scout", "orch", "op", "bob"} {
		id, errOut := raiseFile(t, f, by, "raised-by-"+by)
		it := itemOf(t, f, id)
		if !it.AwaitsConfirmation() || it.Station != "" || it.Unconfirmed.RaisedBy != by {
			t.Errorf("AC1: %s raised by %s does not wait unconfirmed in the inbox: %+v", id, by, it)
		}
		if news := eventsNamed(t, f, "story.new", id); len(news) != 1 || !strings.Contains(news[0].Evidence, `"unconfirmed":true`) {
			t.Errorf("AC1: story.new of %s raised by %s does not record it unconfirmed: %+v", id, by, news)
		}
		if !strings.Contains(errOut, id+" waits unconfirmed in the inbox: raising never queues a story") {
			t.Errorf("AC1: story new as %s did not say the story waits unconfirmed:\n%s", by, errOut)
		}
		if _, err := f.Claim("bob", factory.Claim{Item: id, Interactive: true}); err == nil || !strings.Contains(err.Error(), "waits unconfirmed") {
			t.Errorf("AC1: %s raised by %s was claimable: %v", id, by, err)
		}
	}
	improvement := raiseAs(t, f, "op", "An operator's improvement", factory.OriginImprovement)
	if it := itemOf(t, f, improvement); !it.AwaitsConfirmation() || it.Station != "" {
		t.Errorf("AC1: an improvement raised by a person with role operator was queued: %+v", it)
	}
	if _, err := f.Claim("bob", factory.Claim{Interactive: true}); !errors.Is(err, factory.ErrIdle) {
		t.Fatalf("AC1: a claim of the next work took an unconfirmed story: %v", err)
	}
}

func TestRaisingNeverQueuesAC2AConfirmerConfirmsTheirOwnStoryBySeparateActAndItIsPlaced(t *testing.T) {
	f := confirmingRepo(t)
	for _, by := range []string{"bob", "op", "orch"} {
		id := raiseAs(t, f, by, "Raised and confirmed by "+by, "")
		raised := itemOf(t, f, id).Unconfirmed
		if raised == nil {
			t.Fatalf("AC2: %s raised by %s is not unconfirmed", id, by)
		}
		out, err := confirmCommand(t, f, by, id)
		if err != nil || !strings.Contains(out, id+" confirmed by "+by+": queued at backlog") {
			t.Fatalf("AC2: %s confirming their own story: %q %v", by, out, err)
		}
		confirms := eventsNamed(t, f, factory.OpStoryConfirm, id)
		if len(confirms) != 1 || confirms[0].Actor != by || !strings.Contains(confirms[0].Evidence, `"confirmed_by":"`+by+`"`) ||
			!strings.Contains(confirms[0].Evidence, `"raised_by":"`+by+`"`) || !strings.Contains(confirms[0].Evidence, `"raised_at":"`+raised.At+`"`) {
			t.Fatalf("AC2: story.confirm of %s: %+v", id, confirms)
		}
		if it := itemOf(t, f, id); it.Unconfirmed != nil || it.Station != "backlog" || it.Workflow != "delivery" {
			t.Fatalf("AC2: %s confirmed by %s is not placed: %+v", id, by, it)
		}
	}
	other := raiseAs(t, f, "bob", "Raised by the owner, confirmed by the operator", "")
	if out, err := confirmCommand(t, f, "op", other); err != nil || !strings.Contains(out, other+" confirmed by op: queued at backlog") {
		t.Fatalf("AC2: %q %v", out, err)
	}
	if confirms := eventsNamed(t, f, factory.OpStoryConfirm, other); len(confirms) != 1 || !strings.Contains(confirms[0].Evidence, `"raised_by":"bob"`) {
		t.Fatalf("AC2: story.confirm of %s: %+v", other, confirms)
	}
}

func TestRaisingNeverQueuesAC3AnIntakeOnlyPrincipalOrALeasedRunCannotConfirmAnOwnersStory(t *testing.T) {
	f := confirmingRepo(t)
	id := raiseAs(t, f, "bob", "Raised by the owner", "")
	for _, actor := range []string{"carol", "scout"} {
		if _, err := confirmCommand(t, f, actor, id); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "lacks role operator or orchestrator") {
			t.Errorf("AC3: intake principal %s confirmed: %v", actor, err)
		}
	}
	t.Setenv("SATELLE_ITEM", id)
	if _, err := confirmCommand(t, f, "bob", id); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "runs outside a lease") {
		t.Fatalf("AC3: a run with SATELLE_ITEM set confirmed: %v", err)
	}
	if n := len(eventsNamed(t, f, factory.OpStoryConfirm, id)); n != 0 || !itemOf(t, f, id).AwaitsConfirmation() {
		t.Fatalf("AC3: refused confirms recorded %d events", n)
	}
}

func TestRaisingNeverQueuesAC4UnparkWithoutConfirmKeepsAStoryUnconfirmedAndConfirmKeepsItParked(t *testing.T) {
	f := confirmingRepo(t)
	g := globals{dir: f.Dir, actor: "bob"}
	id, _ := raiseFile(t, f, "bob", "parked-first", "--park")
	if it := itemOf(t, f, id); !it.AwaitsConfirmation() || !it.ParkedInInbox() {
		t.Fatalf("AC4: story new --park did not leave it parked and unconfirmed: %+v", it)
	}
	if _, err := stdout(t, func() error { return parkCommand("unpark", []string{id, "--why", "ready"}, g) }); err != nil {
		t.Fatal(err)
	}
	if it := itemOf(t, f, id); !it.AwaitsConfirmation() || it.Station != "" || it.InboxState() != factory.InboxUnconfirmed {
		t.Fatalf("AC4: unpark without a confirm queued it: %+v", it)
	}
	parked, _ := raiseFile(t, f, "bob", "parked-then-confirmed", "--park")
	if _, err := confirmCommand(t, f, "bob", parked); err != nil {
		t.Fatal(err)
	}
	if it := itemOf(t, f, parked); it.Unconfirmed != nil || !it.ParkedInInbox() || it.Station != "" {
		t.Fatalf("AC4: a confirmed parked story did not stay parked: %+v", it)
	}
	if _, err := stdout(t, func() error { return parkCommand("unpark", []string{parked, "--why", "ready"}, g) }); err != nil {
		t.Fatal(err)
	}
	if it := itemOf(t, f, parked); it.Station != "backlog" {
		t.Fatalf("AC4: unpark of a confirmed story did not place it: %+v", it)
	}
}

func TestRaisingNeverQueuesAC5ASupersedingStoryWaitsUnconfirmedAndLeavesTheOtherUnchanged(t *testing.T) {
	f := confirmingRepo(t)
	other := raiseAs(t, f, "bob", "The story to replace", "")
	if _, err := f.ConfirmStory("bob", other); err != nil {
		t.Fatal(err)
	}
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	was := *before.Items[other]
	history := len(eventsNamed(t, f, factory.OpStoryConfirm, other)) + len(eventsNamed(t, f, "item.place", other))
	id, _ := raiseFile(t, f, "bob", "replacement", "--superseding", other)
	if it := itemOf(t, f, id); !it.AwaitsConfirmation() || it.Station != "" {
		t.Fatalf("AC5: the superseding story did not wait unconfirmed: %+v", it)
	}
	it := itemOf(t, f, other)
	if it.Station != was.Station || it.Finished() != "" || it.Hold != nil || it.Lease != nil || len(it.Superseded) != len(was.Superseded) {
		t.Fatalf("AC5: %s changed when %s was raised: %+v", other, id, it)
	}
	after, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range after.Events[len(before.Events):] {
		if e.Subject == other {
			t.Fatalf("AC5: raising %s recorded %s on %s", id, e.Operation, other)
		}
	}
	if n := len(eventsNamed(t, f, factory.OpStoryConfirm, other)) + len(eventsNamed(t, f, "item.place", other)); n != history {
		t.Fatalf("AC5: %s's history changed", other)
	}
}

func TestRaisingNeverQueuesAC7HelpStoriesSaysRaisingNeverQueuesAndConfirmDoes(t *testing.T) {
	topic, ok := help.Lookup("stories")
	if !ok {
		t.Fatal("AC7: no help topic stories")
	}
	text := strings.Join(strings.Fields(topic.Body), " ")
	for _, want := range []string{
		"CONFIRMATION: raising never queues a story; confirm does.",
		"Every story raised by a principal, whoever raised it (intake, orchestrator, operator or owner, from the command line, the web or MCP), waits in the inbox unconfirmed",
		"the raiser may confirm their own story",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC7: satelle help stories lacks %q", want)
		}
	}
	if strings.Contains(text, "is confirmed by that act") {
		t.Fatal("AC7: satelle help stories still says raising confirms a story")
	}
}

func confirmed(t *testing.T, f *factory.Factory, id string) {
	t.Helper()
	if _, err := f.ConfirmStory("bob", id); err != nil {
		t.Fatalf("confirm %s: %v", id, err)
	}
}
