package main

import (
	"os/user"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestStoriesAreTaggedFromTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "gates = [\"cancel-review\"]\n", "")
	open := w.story("Part one", "a text", `repository = "child"`, `tags = ["epic:cli", "kept"]`)
	ended := w.story("Part two", "a text", `repository = "child"`, `tags = ["epic:cli", "kept"]`)
	w.ok("move", ended, "cancelled", "not needed")
	ids := []string{open, ended}
	show := func(id string) (s shown) {
		w.json(&s, "story", "show", id)
		return s
	}
	before := map[string]shown{open: show(open), ended: show(ended)}
	if !before[ended].Ended {
		t.Fatalf("%s has not ended: %+v", ended, before[ended])
	}
	if out := strings.Fields(w.ok("story", "tag", open, "--add", "epic:web", ended, "--add", "big", "--remove", "epic:cli")); !slices.Equal(out, ids) {
		t.Errorf("it says that it changed %q", out)
	}
	u, err := user.Current()
	w.must(err)
	want := []string{"kept", "epic:web", "big"}
	for _, id := range ids {
		was, now := before[id], show(id)
		if !slices.Equal(now.Tags, want) || !slices.Equal(w.items()[id].Tags, want) {
			t.Errorf("%s has the tags %v, and the list says %v", id, now.Tags, w.items()[id].Tags)
		}
		if now.Step != was.Step || now.Revision != was.Revision || !reflect.DeepEqual(now.Results, was.Results) {
			t.Errorf("%s went from %+v to %+v", id, was, now)
		}
		if e := w.entries(id, "tagged"); len(e) != 1 || e[0].Actor != u.Username || e[0].Kind != "person" || !strings.Contains(string(e[0].Evidence), "added epic:web, big; removed epic:cli") {
			t.Errorf("the ledger records %+v", e)
		}
	}
	if out := w.ok("story", "tag", open, ended, "--add", "big"); !strings.Contains(out, "nothing changed") {
		t.Errorf("tags that are there already are answered with %q", out)
	}
	w.refused("because depends names it", "story", "tag", open, "--add", "after:"+ended)
	w.refused("satelle COMMAND", "story", "tag", open, ended, "big")
	w.env = append(w.env, "SATELLE_ITEM="+open, "SATELLE_SESSION=s")
	w.refused("this is an agent's session", "story", "tag", ended, "--add", "more")
	if n := len(w.entries("", "tagged")); n != 2 {
		t.Errorf("the ledger holds %d changes of tags, and not 2", n)
	}
}
