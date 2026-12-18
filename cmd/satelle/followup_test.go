package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

func storyNewCommand(t *testing.T, g globals, args ...string) (string, error) {
	t.Helper()
	return stdout(t, func() error { return storyCommand(context.Background(), append([]string{"new"}, args...), g) })
}

func TestFollowUpAC1StoryNewInASessionFollowsUpTheLeasedStory(t *testing.T) {
	f, repo, _ := orchestratedRepo(t)
	if err := f.AddPrincipal("bob", "worker", kernel.Principal{Roles: []string{"developer", factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	parent := raiseAs(t, f, "bob", "The leased story", "")
	confirmed(t, f, parent)
	it, err := f.Claim("worker", factory.Claim{Item: parent})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("SATELLE_ITEM", parent)
	t.Setenv("SATELLE_EPOCH", strconv.FormatUint(it.Lease.Epoch, 10))
	p, _ := writeStory(t, repo, "stories/gap.md", "A gap found mid-story")
	out, err := storyNewCommand(t, globals{dir: f.Dir}, p)
	if err != nil {
		t.Fatal(err)
	}
	child := strings.Fields(out)[0]
	got := itemOf(t, f, child)
	if got.FollowUpOf != parent || !strings.Contains(strings.Join(got.Tags, ","), "follow-up-of:"+parent) || !got.AwaitsConfirmation() || got.Station != "" {
		t.Fatalf("AC1: %s raised in the session of %s: %+v", child, parent, got)
	}
	if news := eventsNamed(t, f, "story.new", child); len(news) != 1 || news[0].Actor != "worker" ||
		!strings.Contains(news[0].Evidence, `"follow_up_of":"`+parent+`"`) || !strings.Contains(news[0].Evidence, `"unconfirmed":true`) {
		t.Fatalf("AC1: story.new %+v", news)
	}
}

func TestFollowUpAC4StoryNewFollowUpOfOutsideALease(t *testing.T) {
	f, repo, _ := flowRepo(t, 10)
	parent := raiseAs(t, f, "bob", "The parent", "")
	g := globals{dir: f.Dir, actor: "bob"}
	if _, err := storyNewCommand(t, g, "--follow-up-of"); err == nil {
		t.Fatal("AC4: --follow-up-of with no ID was accepted")
	}
	missing, _ := writeStory(t, repo, "stories/missing.md", "Names no story")
	if _, err := storyNewCommand(t, g, missing, "--follow-up-of", "sto_00000000"); err == nil || !strings.Contains(err.Error(), "no story sto_00000000") {
		t.Fatalf("AC4: a follow-up of nothing: %v", err)
	}
	p, _ := writeStory(t, repo, "stories/later.md", "Found later")
	out, err := storyNewCommand(t, g, "--follow-up-of="+parent, p)
	if err != nil {
		t.Fatal(err)
	}
	child := strings.Fields(out)[0]
	if got := itemOf(t, f, child); got.FollowUpOf != parent || !got.AwaitsConfirmation() || got.Unconfirmed.RaisedBy != "bob" {
		t.Fatalf("AC4: %+v", got)
	}
}

func TestFollowUpAC3ShowListAndTUINameTheParentAndItsState(t *testing.T) {
	f, _, _ := flowRepo(t, 10)
	parent := raiseAs(t, f, "bob", "The parent", "")
	confirmed(t, f, parent)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "The follow-up", FollowUpOf: parent,
		Body: "## Description\nfollow\n\n## Acceptance criteria\n1. Given a, when b, then c."})
	if err != nil {
		t.Fatal(err)
	}
	child := r.ID
	want := parent + " (queued) The parent"
	show, err := stdout(t, func() error { return showCommand([]string{child}, globals{dir: f.Dir}) })
	if err != nil || !strings.Contains(show, "follow-up of: "+want) {
		t.Fatalf("AC3: satelle show %v:\n%s", err, show)
	}
	rows := listedRows(t, f, "--state", frame.Unconfirmed)
	if len(rows) != 1 || rows[0].ID != child || rows[0].FollowUpOf == nil || rows[0].FollowUpOf.ID != parent || rows[0].FollowUpOf.State != frame.Queued {
		t.Fatalf("AC3: --state unconfirmed --json rows %+v", rows)
	}
	list, err := stdout(t, func() error { return storyList([]string{"--state", "unconfirmed"}, globals{dir: f.Dir, actor: "bob"}) })
	if err != nil || !strings.Contains(list, "FOLLOW-UP OF") || !strings.Contains(list, parent+" (queued)") {
		t.Fatalf("AC3: story list --state unconfirmed %v:\n%s", err, list)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := frame.Build(s, frame.Settings{Now: time.Now()})
	var details string
	for i := range 3 {
		details += strings.Join(tui.Render(fr, tui.View{Detail: true, Selected: i}, 100, 0), "\n")
	}
	if !strings.Contains(details, "Follow-up of: "+want) {
		t.Fatalf("AC3: the TUI detail lacks the parent:\n%s", details)
	}
}
