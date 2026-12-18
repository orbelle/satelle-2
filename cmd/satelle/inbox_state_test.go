package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/tui"
)

func TestInboxAC5StatusTuiAndStoryListShowTheInbox(t *testing.T) {
	f, repo, apply := gatedRepo(t)
	apply()
	g := globals{dir: f.Dir, actor: "bob"}
	t.Setenv("SATELLE_ITEM", "")
	returnedPath := filepath.Join(repo, "stories/returned.md")
	gatedStory(t, returnedPath, "title = \"returned story\"\nworkflow = \"delivery\"\n", "a draft")
	returned := submit(t, g, returnedPath)
	confirmed(t, f, returned)
	parkedPath := filepath.Join(repo, "stories/parked.md")
	gatedStory(t, parkedPath, "title = \"parked story\"\nworkflow = \"delivery\"\n", "a parked draft")
	parked := submit(t, g, "--park", parkedPath)
	confirmed(t, f, parked)
	heldPath := filepath.Join(repo, "stories/held.md")
	gatedStory(t, heldPath, "title = \"held story\"\nworkflow = \"delivery\"\n", "a held draft")
	held := submit(t, g, heldPath)
	confirmed(t, f, held)
	reviseStoryFile(t, heldPath, "a held draft", "a held draft, still not it")
	if _, err := stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", heldPath, "--why", "second try"}, g)
	}); err != nil {
		t.Fatal(err)
	}
	if it := stationOf(t, f, held); it.InboxState() != factory.InboxHeld {
		t.Fatalf("not held in the inbox: %+v", it)
	}

	listed, err := stdout(t, func() error { return storyList([]string{"--state", "inbox"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{returned: "returned  1", parked: "parked    1", held: "held      2"} {
		line := lineWith(listed, id)
		if !strings.Contains(line, want) {
			t.Fatalf("story list --state inbox row for %s lacks %q:\n%s", id, want, listed)
		}
	}

	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr, err := monitorFrame(s, filepath.Join(repo, ".satelle"), "")
	if err != nil {
		t.Fatal(err)
	}
	if c := fr.Counts.Inbox; c == nil || c.Returned != 1 || c.Parked != 1 || c.Held != 1 || fr.Counts.Parked != 0 || fr.Counts.Held != 0 {
		t.Fatalf("status counts: %+v %+v", fr.Counts, fr.Counts.Inbox)
	}
	screen := strings.Join(tui.Render(fr, tui.View{}, 80, 0), "\n")
	for _, want := range []string{
		"3 inbox (1 returned, 1 parked, 1 held, 0 submitted)",
		"Inbox: 3 inbox",
		returned + " returned rev 1 returned story",
		held + " held rev 2 held story",
		parked + " parked rev 1 parked story",
		"finding: ready: field \"description\" must match",
		"recovery: satelle resume " + held,
	} {
		if !strings.Contains(screen, want) {
			t.Fatalf("status lacks %q:\n%s", want, screen)
		}
	}

	out, err := stdout(t, func() error { return resumeCommand([]string{held, "--why", "author has the fix"}, g) })
	if err != nil || !strings.Contains(out, "resumed in the inbox") {
		t.Fatalf("resume of an inbox hold: %s %v", out, err)
	}
	reviseStoryFile(t, heldPath, "a held draft, still not it", "ready to start")
	out, err = stdout(t, func() error {
		return storyCommand(context.Background(), []string{"revise", heldPath, "--why", "ready now"}, g)
	})
	if err != nil || !strings.Contains(out, "placed at backlog") {
		t.Fatalf("revise after resume: %s %v", out, err)
	}
}

func lineWith(text, id string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, id) {
			return line
		}
	}
	return ""
}

func TestInboxAC6HelpStoriesDescribesTheInbox(t *testing.T) {
	topic, ok := help.Lookup("stories")
	if !ok {
		t.Fatal("no stories topic")
	}
	body := topic.Body
	for _, want := range []string{"INBOX", "satelle story revise FILE --why REASON", "story new --park FILE", "frozen once placed", "returned", "held in the inbox", "satelle resume ID", "--state inbox"} {
		if !strings.Contains(body, want) {
			t.Fatalf("help stories lacks %q", want)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "STATUS IN THIS BUILD") && (strings.Contains(line, "inbox") || strings.Contains(strings.ToLower(line), "revise")) {
			t.Fatalf("a STATUS IN THIS BUILD caveat about the inbox remains: %s", line)
		}
	}
	if strings.Contains(body, "not\nbuilt yet") || strings.Contains(body, "once the inbox is built") {
		t.Fatal("help stories still says the inbox is not built")
	}
}
