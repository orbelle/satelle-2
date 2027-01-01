package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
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
	lack := w.lackIsListed()
	w.until("both are judged", func() bool {
		return !slices.ContainsFunc(w.status().Held, func(h engine.Held) bool { return !strings.HasPrefix(h.Said, "story-shape passed") })
	})
	out := w.ok("status")
	want := `(?m)^Actions ` + fmt.Sprint(2+lack) + `\n  ` + id + `  inbox +` + who + ` +` + title + ` +\d+[sm]\n    raised \d+[sm] ago by ` + regexp.QuoteMeta(u.Username) + ` through the terminal; waits for a move to backlog by ` + by + `\n` +
		`    story-shape passed.*\n    move ` + id + ` backlog\|blocked\|cancelled REASON$`
	if !regexp.MustCompile(want).MatchString(out) {
		t.Fatalf("status is\n%s", out)
	}
	s := w.status()
	if slices.ContainsFunc(slices.Concat(s.Waits, s.Person), func(l factory.Line) bool { return l.Item == id }) {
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

func TestAnItemWaitsForTheOrchestratorUntilItsFilesAreThereAndThenGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const id = "sto_article"
	files, git := filepath.Join(w.stage, "elsewhere"), filepath.Join(w.stage, "elsewhere.git")
	w.write(filepath.Join(files, "attachments/article.txt"), "A ledger only grows.\n")
	w.git(w.stage, "init", "--quiet", "--bare", git)
	there := []string{"--git-dir=" + git, "--work-tree=" + files}
	w.git(files, append(there, "add", "--all")...)
	revision := w.git(files, append(there, "write-tree")...)
	w.growAt(func() time.Time { return time.Now().Add(-11 * time.Minute) }, func(g *grown, b *engine.Book) {
		w.must(b.Create(id, engine.Created{Title: "On ledgers", Text: "Say what a ledger is.\nmake attachments/article.txt A ledger only grows. | A ledger only grows, still.", Category: "article"}, g.by))
		due, err := b.Due()
		w.must(err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
		w.must(b.Do(due[i], satelle, "here"))
		r := due[i].Answer(engine.Passed, "it is written")
		r.After = &engine.Revision{ID: revision}
		w.must(b.Finish(r, satelle))
	})
	why := "waits for its files at revision " + revision[:12] + ", which the lead does not hold: host did the last work on them"
	stands := func() (as []string) {
		for _, v := range w.status().Views {
			for _, e := range v.Entries {
				if e.ID == id {
					as = append(as, e.Stands)
				}
			}
		}
		return as
	}
	w.contains(w.ok("status"), id, why)
	w.contains(w.ok("begin"), id, why)
	w.contains(w.brief(w.factory), "Waits for the orchestrator: 1\n", id, why)
	if as := stands(); !slices.Equal(as, []string{engine.Orchestrator}) {
		t.Errorf("while its files are missing it stands as %q", as)
	}

	w.must(os.MkdirAll(w.path("runtime/files"), 0o755))
	w.must(os.MkdirAll(w.path("runtime/work"), 0o755))
	w.must(os.Rename(git, w.path("runtime/files/"+id+".git")))
	w.must(os.Rename(files, w.path("runtime/work/"+id)))
	if said := w.ok("status") + w.ok("begin"); strings.Contains(said, "waits for its files") || slices.Contains(stands(), engine.Orchestrator) {
		t.Errorf("with its files there it is said:\n%s", said)
	}
	w.serve()
	w.at("sign-off", id)
	w.stop()
}
