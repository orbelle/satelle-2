package main

import (
	"encoding/json"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (w *world) correction(text string) string {
	w.t.Helper()
	file := filepath.Join(w.stage, "correction.toml")
	w.write(file, text)
	return file
}

func TestAStoryThatAGateSentBackIsRevisedAndGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "scripts/story-shape", `test -s "$SATELLE_STORY"`, `grep -q make "$SATELLE_STORY"`)
	id := w.story("Part one", "a text", `repository = "child"`, `tags = ["old"]`)
	w.serve()
	w.until("the story waits until it changes", func() bool {
		person := w.status().Person
		return len(person) == 1 && strings.Contains(person[0].What, "the story says nothing")
	})
	text := part("one", "2", "2")
	w.ok("story", "revise", id, w.correction("title = \"Part one, corrected\"\ncategory = \"bug\"\ntags = [\"new\"]\nrepository = \"child\"\ntext = '''\n"+text+"\n'''\n"))
	w.at("done", id)
	w.stop()
	var s shown
	w.json(&s, "story", "show", id)
	if s.Title != "Part one, corrected" || strings.TrimSpace(s.Text) != text || s.Category != "bug" || !slices.Equal(s.Tags, []string{"new"}) {
		t.Errorf("the story says %+v", s.row)
	}
	u, err := user.Current()
	w.must(err)
	if e := w.entries(id, "reworded"); len(e) != 1 || e[0].Actor != u.Username || e[0].Kind != "person" || e[0].Step != "backlog" {
		t.Errorf("the ledger records %+v", e)
	}
	var before struct {
		Title string
		Tags  []string
	}
	w.must(json.Unmarshal(w.entries(id, "created")[0].Evidence, &before))
	if before.Title != "Part one" || !slices.Equal(before.Tags, []string{"old"}) {
		t.Errorf("the ledger says that the story said %+v", before)
	}
	w.refused(id+" ended at done", "story", "revise", id, w.correction("title = \"late\"\nrepository = \"child\"\n"))
}

func TestARevisionIsReadAsANewStoryIsAndMovesItNowhere(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text")
	before := w.ok("log")
	for want, text := range map[string]string{
		"unknown key colour":                    "title = \"x\"\ncolour = \"red\"\n",
		"title is missing":                      "text = \"x\"\n",
		`repository "moon" is not in`:           "title = \"x\"\nrepository = \"moon\"\n",
		`cannot be moved to repository ""`:      "title = \"x\"\n",
		`cannot be moved to workflow "article"`: "title = \"x\"\nrepository = \"child\"\ncategory = \"article\"\n",
	} {
		w.refused(want, "story", "revise", id, w.correction(text))
	}
	file := w.correction("title = \"x\"\nrepository = \"child\"\n")
	w.refused("there is no item sto_none", "story", "revise", "sto_none", file)
	w.refused("satelle COMMAND", "story", "revise", id)
	if got := w.refusals(); len(got) != 1 || !strings.HasPrefix(got[0], "story revise by ") {
		t.Errorf("the ledger holds the refusals %q, and not only the one of the unknown key", got)
	}
	after := strings.Join(slices.DeleteFunc(strings.Split(w.ok("log"), "\n"), func(l string) bool { return strings.Contains(l, " machine.refused ") }), "\n")
	if after != before {
		t.Fatalf("a refused revision changed the ledger from\n%s\nto\n%s", before, after)
	}
}

func TestAStoryRevisedToAnotherRepositoryIsDoneThere(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "scripts/story-shape", `test -s "$SATELLE_STORY"`, `grep -q make "$SATELLE_STORY"`,
		"workflows/factory.toml", "[[workflows.rule]]", "[[workflows.rule]]\nrepository = \"factory\"\nworkflow = \"substrate\"\n\n[[workflows.rule]]",
		"scripts/validate", `test -s .satelle/satelle.toml`, "echo \"$SATELLE_REPOSITORY\" > \"$STAGE/validated\"\ntest -s .satelle/satelle.toml")
	id := w.story("Part one", "a text", `repository = "child"`)
	stopped := w.story("Part two", "a text", `repository = "child"`)
	w.ok("move", stopped, "blocked", "stop")
	w.refused(`cannot be moved to repository "factory"`, "story", "revise", stopped, w.correction("title = \"x\"\nrepository = \"factory\"\n"))
	w.serve()
	w.until("the story waits until it changes", func() bool { return len(w.status().Person) == 2 })
	if got := w.items()[id]; got.Workflow != "delivery" || got.Repository != "child" {
		t.Fatalf("%+v", got)
	}
	w.ok("story", "revise", id, w.correction("title = \"Part one\"\nrepository = \"factory\"\ntext = \"make .satelle/note one | one\"\n"))
	w.at("done", id)
	if got := w.items()[id]; got.Workflow != "substrate" || got.Repository != "factory" || strings.TrimSpace(w.read("validated")) != w.factory {
		t.Fatalf("%+v, judged in %s", got, w.read("validated"))
	}
	if got := w.git(w.factory, "show", "HEAD:.satelle/note"); got != "one" {
		t.Fatalf("the factory holds %q", got)
	}
	w.stop()
}

func TestAnItemThatWaitsForAnAnswerTakesNoPlaceAndNoSession(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1",
		"workflows/factory.toml", `limit = "5d"`, "limit = \"5d\"\nevery = \"1s\"",
		"scripts/legal-answer", `test -e "$STAGE/legal-answer"`, "while [ ! -e \"$STAGE/legal-answer\" ]; do echo > \"$STAGE/looking\"; sleep 0.1; done\ntest -e \"$STAGE/legal-answer\"")
	article := func(name string) string {
		return w.story(name, "Say it.\nmake attachments/article.txt "+name+" | "+name, `category = "article"`)
	}
	first := article("one")
	w.serve()
	w.at("sign-off", first)
	w.until("the editor is asked", func() bool { return len(w.status().Person) == 1 })
	w.ok("answer", first, "editor", "yes", "good")
	w.until("the answer is looked for", func() bool { return w.read("looking") != "" })
	second := article("two")
	w.at("sign-off", second)
	if got := w.items()[first].Step; got != "sign-off" {
		t.Fatalf("the first is at %s", got)
	}
	w.write(w.stage+"/legal-answer", "yes\n")
	w.at("done", first)
	w.stop()
}
