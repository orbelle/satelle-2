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
		`cannot be moved to repository "facto`:  "title = \"x\"\nrepository = \"factory\"\n",
		`cannot be moved to repository ""`:      "title = \"x\"\n",
		`cannot be moved to workflow "article"`: "title = \"x\"\nrepository = \"child\"\ncategory = \"article\"\n",
	} {
		w.refused(want, "story", "revise", id, w.correction(text))
	}
	file := w.correction("title = \"x\"\nrepository = \"child\"\n")
	w.refused("there is no item sto_none", "story", "revise", "sto_none", file)
	w.refused("satelle-next COMMAND", "story", "revise", id)
	if after := w.ok("log"); after != before {
		t.Fatalf("a refused revision changed the ledger from\n%s\nto\n%s", before, after)
	}
}
