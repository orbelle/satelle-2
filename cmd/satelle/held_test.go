package main

import (
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAC4TheScreenShowsAHeldStoryAt80By24(t *testing.T) {
	t.Parallel()
	s := busy(2)
	title := strings.Repeat("A long title of a story ", 9)
	for i := range 2 {
		s.Held = append(s.Held, engine.Held{ID: fmt.Sprintf("sto_1234567%d", i), Title: title, Step: "inbox", Raised: engine.Raised{By: "ann", Kind: ledger.KindAgent, At: *ago(100 * time.Hour)},
			Said: "validate failed: " + strings.Repeat("it does not say who wants it, ", 20), Awaits: "waits for a change", To: []string{"backlog", "returned", "cancelled", "a-step-with-a-longer-name", "blocked"}, Asks: true})
	}
	rows := frame(s, nil, 80, 24)
	text := strings.Join(rows, "\n")
	if len(rows) != 24 || slices.ContainsFunc(rows, func(row string) bool { return cells(row) > 80 }) {
		t.Errorf("it does not fit:\n%s", text)
	}
	want := `(?m)^held 2, 1 shown\n  sto_12345670  (.{40,})…  inbox  100h0m\d+s ago\n` +
		`    raised by ann through an AI client; waits for a change\n    validate failed: it does not say .*…\n` +
		`    move sto_12345670 backlog\|returned\|cancelled REASON\n    move sto_12345670 a-step-with-a-longer-name\|blocked REASON$`
	if !regexp.MustCompile(want).MatchString(text) {
		t.Errorf("the screen is\n%s", text)
	}
	for _, part := range []string{"runs", "waits", "queues", "needs a person"} {
		if !regexp.MustCompile(`(?m)^` + part + ` 2.*\n  \S`).MatchString(text) {
			t.Errorf("%s is not shown:\n%s", part, text)
		}
	}
	if got := strings.Join(frame(s, nil, 80, 60), "\n"); strings.Count(got, "raised by ann") != 2 || !strings.Contains(got, "\nheld 2\n") {
		t.Errorf("with room for all the screen is\n%s", got)
	}
}

func inboxed(t *testing.T) *world {
	t.Helper()
	return newWorld(t, "workflows/delivery.toml", `start = "backlog"`, "start = \"inbox\"\nwaits = \"backlog\"",
		"workflows/delivery.toml", "[steps.backlog]\ngates = [\"story-shape\"]", "[steps.inbox]\ngates = [\"story-shape\"]\n\n[steps.backlog]",
		"workflows/delivery.toml", "[[route]]", "[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\nby = [\"owner\"]\n\n[[route]]")
}

func TestAC4StatusListsTheHeldStoriesAndMoveDecides(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	u, err := user.Current()
	w.must(err)
	title := strings.TrimSpace(strings.Repeat("a long title ", 12))
	id, other := w.story(title, "a text"), w.story("Another", "a text", `repository = "child"`, `tags = ["after:sto_none"]`)
	w.serve()
	w.until("both are judged", func() bool {
		return !slices.ContainsFunc(w.status().Held, func(h engine.Held) bool { return !strings.HasPrefix(h.Said, "story-shape passed") })
	})
	out := w.ok("status")
	want := `(?m)^held\n  ` + id + `  ` + title + `  inbox  \S+ ago\n    raised by ` + regexp.QuoteMeta(u.Username) + ` through the terminal; waits for a move to backlog by owner\n` +
		`    story-shape passed.*\n    move ` + id + ` backlog\|blocked\|cancelled REASON$`
	if !regexp.MustCompile(want).MatchString(out) {
		t.Fatalf("status is\n%s", out)
	}
	s := w.status()
	if slices.ContainsFunc(slices.Concat(s.Waits, s.Person), func(l host.Line) bool { return l.Item == id }) {
		t.Fatalf("a held story is listed twice: %+v %+v", s.Waits, s.Person)
	}
	w.ok("move", other, "backlog", "agreed")
	w.ok("move", id, "blocked", "say more")
	w.at("backlog", other)
	w.at("blocked", id)
	if s := w.status(); len(s.Held) != 1 || s.Held[0].ID != id || s.Held[0].Step != "blocked" || !s.Held[0].Asks || len(s.Person) != 0 {
		t.Fatalf("%+v %+v", s.Held, s.Person)
	}
}

func TestAC5StoryNewSaysWhereTheStoryIsAndWhatItWaitsFor(t *testing.T) {
	t.Parallel()
	w := inboxed(t)
	file := filepath.Join(w.stage, "s.toml")
	w.write(file, "title = \"One\"\nrepository = \"child\"\n")
	cmd := w.command("story", "new", file)
	var said strings.Builder
	cmd.Stderr = &said
	out, err := cmd.Output()
	w.must(err)
	id := strings.TrimSpace(string(out))
	if _, there := w.items()[id]; !there {
		t.Fatalf("standard output is %q", out)
	}
	if got := said.String(); got != id+" is at inbox and waits for gate story-shape, then for a move to backlog by owner\n" {
		t.Fatalf("it says %q", got)
	}
}
