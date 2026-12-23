package main

import (
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestARequestBecomesStoriesInTwoRepositoriesAndClosesWhenTheyEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("workflows/request.toml"), `name = "request"
start = "new"

[steps.new]
agent = "planner"
skill = "plan"
raises = { workflows = ["errand"], most = 3 }
pass = "processed"

[steps.processed]
stories = { done = ["done"], cancelled = "dropped" }
pass = "closed"

[steps.closed]
end = true

[steps.dropped]
end = true
`)
	w.write(w.path("workflows/errand.toml"), `name = "errand"
start = "todo"

[steps.todo]

[steps.done]
end = true

[steps.cancelled]
end = true

[[route]]
from = ["todo"]
to = "done"

[[route]]
from = ["todo"]
to = "cancelled"
`)
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"request\"\nworkflow = \"request\"\n\n[[workflows.rule]]\ncategory = \"errand\"\nworkflow = \"errand\"\n\n[depends]")
	w.commit(w.factory, "An inbox")
	w.ok("apply")
	open := w.story("Paint the door", "It is grey.", `category = "errand"`, `repository = "child"`)
	id := w.story("Make it nice", `gives-new "stories":[{"title":"Mend the lamp","category":"errand","repository":"child"},{"title":"Write it down","category":"errand","repository":"factory"}],"joins":["`+open+`"]`,
		`category = "request"`, `source = "slack"`, `source_name = "#house"`)
	w.serve()
	w.at("processed", id)
	items := w.items()
	asked := items[id]
	if asked.Source != "slack" || asked.SourceName != "#house" || len(asked.Stories) != 3 || len(items) != 4 {
		t.Fatalf("the request is listed as %+v, among %d", asked, len(items))
	}
	homes := map[string]string{}
	for _, l := range asked.Stories {
		it := items[l.ID]
		homes[it.Title] = it.Repository
		if l.Step != "todo" || !slices.Equal(it.From, []string{id}) {
			t.Errorf("%+v is listed as %+v", l, it)
		}
		if l.ID != open && (it.Source != "a step" || it.SourceName != id) {
			t.Errorf("%s came from %s %s", l.ID, it.Source, it.SourceName)
		}
	}
	if len(homes) != 3 || homes["Mend the lamp"] != "child" || homes["Write it down"] != "factory" || homes["Paint the door"] != "child" {
		t.Errorf("the stories are %v", homes)
	}
	u, err := user.Current()
	w.must(err)
	if it := items[open]; it.Source != "the terminal" || it.SourceName != u.Username {
		t.Errorf("a story that says nothing came from %s %s", it.Source, it.SourceName)
	}
	said := map[string]engine.Entry{}
	for _, v := range w.status().Views {
		for _, e := range v.Entries {
			said[e.ID] = e
		}
	}
	if e := said[id]; e.Origin != (engine.Origin{Source: "slack", Name: "#house"}) || !slices.Equal(e.Stories, asked.Stories) || !slices.Equal(said[open].From, []string{id}) {
		t.Errorf("status says %+v and %+v", e, said[open])
	}
	shows := func(id string, want ...string) {
		t.Helper()
		shown := strings.Join(strings.Fields(w.ok("story", "show", id)), " ")
		for _, text := range want {
			if !strings.Contains(shown, text) {
				t.Errorf("story show does not hold %q:\n%s", text, shown)
			}
		}
	}
	shows(id, "source slack #house", open+" at todo")
	shows(open, "source the terminal "+u.Username, "from "+id)
	for i, l := range asked.Stories {
		if got := w.items()[id].Step; got != "processed" {
			t.Fatalf("with %d of 3 ended the request is at %s", i, got)
		}
		w.ok("move", l.ID, []string{"cancelled", "done", "cancelled"}[i])
	}
	w.at("closed", id)
	shows(id, asked.Stories[1].ID+" at done")
	w.stop()
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	if len(prompts) != 1 || !strings.Contains(w.read("sessions/"+filepath.Base(prompts[0])), "- workflows that new stories may come to: errand\n- most stories that the item may have: 3\n") {
		t.Errorf("%d sessions were held, or the agent is not told what it may raise", len(prompts))
	}
}
