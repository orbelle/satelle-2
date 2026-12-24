package main

import (
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

func inboxed(t *testing.T, by ...string) *world {
	t.Helper()
	return newWorld(t, "workflows/delivery.toml", `start = "backlog"`, "start = \"inbox\"\nwaits = \"backlog\"",
		"workflows/delivery.toml", "[steps.backlog]\ngates = [\"story-shape\"]", "[steps.inbox]\ngates = [\"story-shape\"]\n\n[steps.backlog]",
		"workflows/delivery.toml", "[[route]]", "[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\nby = [\""+strings.Join(append([]string{"owner"}, by...), `", "`)+"\"]\n\n[[route]]")
}

func TestStatusListsTheHeldStoriesAndMoveDecides(t *testing.T) {
	t.Parallel()
	for who, by := range map[string][]string{engine.Operator: nil, engine.Orchestrator: {engine.Orchestrator}} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			listsAndMoves(t, inboxed(t, by...), who, strings.Join(append([]string{"owner"}, by...), " or "))
		})
	}
}

func listsAndMoves(t *testing.T, w *world, who, by string) {
	t.Helper()
	u, err := user.Current()
	w.must(err)
	title := strings.TrimSpace(strings.Repeat("a long title ", 12))
	id, other := w.story(title, "a text"), w.story("Another", "a text", `repository = "child"`, `tags = ["after:sto_none"]`)
	w.serve()
	w.until("both are judged", func() bool {
		return !slices.ContainsFunc(w.status().Held, func(h engine.Held) bool { return !strings.HasPrefix(h.Said, "story-shape passed") })
	})
	out := w.ok("status")
	want := `(?m)^Actions 2\n  ` + id + `  inbox  ` + who + `  ` + title + `  \d+[sm]\n    raised \d+[sm] ago by ` + regexp.QuoteMeta(u.Username) + ` through the terminal; waits for a move to backlog by ` + by + `\n` +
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

func TestStoryNewSaysWhereTheStoryIsAndWhatItWaitsFor(t *testing.T) {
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
