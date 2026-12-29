package main

import (
	"encoding/json"
	"os/user"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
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
	w.refused("there is no item sto_9", "story", "tag", open, "--add", "small", "sto_9")
	w.refused("tag risk:high of "+open+" needs a reason", "story", "tag", open, "--add", "risk:high")
	if n := len(w.entries("", "tagged")); n != 2 {
		t.Errorf("what was refused is among the %d changes of tags", n)
	}
	w.ok("story", "tag", open, "--add", "risk:high", "it opens a port")
	if e := w.entries(open, "tagged"); len(e) != 2 || !strings.Contains(string(e[1].Evidence), "added risk:high: it opens a port") {
		t.Errorf("the ledger records %+v", e)
	}
	w.refused("with satelle story revise", "story", "tag", open, "--remove", "risk:high", "it is shut")
	w.env = append(w.env, "SATELLE_ITEM="+open, "SATELLE_SESSION=s")
	w.refused("this is an agent's session", "story", "tag", ended, "--add", "more")
	if n := len(w.entries("", "tagged")); n != 3 {
		t.Errorf("the ledger holds %d changes of tags, and not 3", n)
	}
}

func TestAReviewThatAnAgentAsksForByATagIsHeldAndTheLogSaysWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "agent = \"planner\"\n", "agent = \"planner\"\nadds_tags = [\"risk:high\"]\n",
		"workflows/factory.toml", "review = \"plan-review\"\n", "review = \"plan-review\"\nadds_tags = [\"calm\"]\n")
	id := w.story("Part one", part("one", "1", "2")+`
gives-plan "tags":[{"tag":"risk:high","reason":"it opens a port"},{"tag":"wild","reason":"why not"}]`)
	without := w.story("Part two", part("two", "1", "2"))
	w.serve()
	w.until("the owner is asked", func() bool { return len(w.status().Person) == 1 })
	w.ok("answer", id, "owner", "yes", "the port is fine")
	w.at("done", id, without)
	w.stop()
	sessions, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	offered := map[string]int{}
	for _, file := range sessions {
		name := "sessions/" + strings.TrimSuffix(filepath.Base(file), ".prompt")
		prompt := w.read(name + ".prompt")
		told, want := prompt+w.read(name+".args"), ""
		switch {
		case strings.Contains(prompt, "\n- gate: plan-review\n"):
			want = "calm"
		case strings.Contains(prompt, "\n- step: plan\n") && !strings.Contains(prompt, "\n- gate: "):
			want = "risk:high"
		}
		offered[want]++
		for _, tag := range []string{"calm", "risk:high"} {
			if strings.Contains(told, `"enum":["`+tag+`"]`) != (tag == want) {
				t.Errorf("a session that may add %q is told\n%s", want, told)
			}
		}
	}
	if offered["calm"] != 2 || offered["risk:high"] != 2 || offered[""] == 0 {
		t.Errorf("the sessions by the tag that they may add are %v", offered)
	}
	passed := func(id, gate string) bool {
		return slices.ContainsFunc(w.entries(id, "finished"), func(e entry) bool {
			var said engine.Result
			w.must(json.Unmarshal(e.Evidence, &said))
			return said.Gate == gate && said.Verdict == engine.Passed
		})
	}
	for _, gate := range []string{"security", "owner"} {
		if !passed(id, gate) || passed(without, gate) {
			t.Errorf("gate %s did not judge only the story with the tag", gate)
		}
	}
	for _, command := range [][]string{{"log", id}, {"story", "show", id}} {
		var line string
		out := w.ok(command...)
		for each := range strings.Lines(out) {
			if strings.Contains(each, "tagged") {
				line += each
			}
		}
		for _, want := range []string{" plan ", "planner", "added risk:high: it opens a port"} {
			if !strings.Contains(line, want) {
				t.Errorf("%v does not say %q of the tag: %s", command, want, line)
			}
		}
		if !strings.Contains(out, `tag "wild" is not added: step plan does not list it`) {
			t.Errorf("%v does not name the tag that was not listed: %s", command, out)
		}
	}
}
