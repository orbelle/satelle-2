package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestAPersonInAShellDoesAndReadsWhatTheirRolesAllow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[people]", `[roles]
user = ["ask", "follow"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", `["owner", "editor"]`, `["user"]`, "machines.toml", "max_stories = 4", "max_stories = 9")
	u, err := user.Current()
	w.must(err)
	env := w.env
	session := append(slices.Clone(env), "CLAUDECODE=1")
	own := w.story("Mine", "a text")
	w.env = session
	other := w.story("Theirs", "a text")
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	action := w.ok("ask", other, file)
	w.env = env

	if out := w.ok("story", "show", own); !strings.Contains(out, "Mine") {
		t.Errorf("story show says %s", out)
	}
	if out := w.ok("log", own); !strings.Contains(out, u.Username+" as user") {
		t.Errorf("the ledger does not name the role: %s", out)
	}
	if items := w.items(); len(items) != 1 || items[own].Title != "Mine" {
		t.Errorf("story ls lists %+v", items)
	}
	seen := w.query(question(`"stories":{},"actions":{},"messages":{},"runs":{},"events":{}`))
	for _, part := range []string{"actions", "messages", "runs"} {
		if rows := seen.Parts[part].Rows; len(rows) != 0 {
			t.Errorf("query gives them %s of others: %v", part, rows)
		}
	}
	if ids := seen.of("stories", "id"); len(ids) != 1 || ids[0] != own {
		t.Errorf("query gives them the stories %v", ids)
	}
	if items := seen.of("events", "item"); len(items) == 0 || slices.ContainsFunc(items, func(id any) bool { return id != own }) {
		t.Errorf("query gives them the events of %v", items)
	}
	message := w.ok("message", "tell", other, "Please hold it")
	w.write(w.path("skills/more.md"), "more\n")
	w.commit(w.factory, "More")
	for _, c := range []struct {
		right string
		args  []string
	}{
		{"see", []string{"status"}},
		{"see", []string{"log"}},
		{"see", []string{"role", "--machine"}},
		{"see", []string{"brief", "--role"}},
		{"see", []string{"query", question(`"machines":{}`)}},
		{"see", []string{"query", question(`"stories":{},"machines":{}`)}},
		{"see", []string{"log", other}},
		{"see", []string{"story", "show", other}},
		{"change", []string{"move", own, "blocked", "stop"}},
		{"change", []string{"hold", own, "why"}},
		{"change", []string{"hold", other, "--for", message, "why"}},
		{"change", []string{"message", "answer", message, "I do"}},
		{"answer", []string{"reply", action, "done", "7"}},
		{"answer", []string{"claude", "install", "automode"}},
		{"answer", []string{"setting", "max_stories=2", "why"}},
		{"answer", []string{"exception", "begin", "child", "--for", "1h", "the press is down"}},
		{"answer", []string{"exception", "end", "all of it"}},
		{"manage", []string{"apply"}},
	} {
		w.refused("this needs the right "+c.right, c.args...)
	}

	w.env = session
	w.ok("hold", other, "why")
	if out := w.ok("log", other); !strings.Contains(out, "claude as orchestrator") || !strings.Contains(out, u.Username+" as user") {
		t.Errorf("the ledger does not name the orchestrator: %s", out)
	}
	w.refused("this needs the right manage", "apply")
	machine, err := os.Hostname()
	w.must(err)
	w.orchestrates(machine)
}

func TestAContributorInAShellChangesOnlyTheStoriesTheyContributeTo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[people]", `[roles]
writer = ["contribute"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", `["owner", "editor"]`, `["writer"]`)
	u, err := user.Current()
	w.must(err)
	env := w.env
	session := append(slices.Clone(env), "CLAUDECODE=1")
	own := w.story("Mine", "a text")
	w.env = session
	other := w.story("Theirs", "a text")
	w.env = env
	file := filepath.Join(w.stage, "words.toml")
	w.write(file, "title = \"Better\"\ntext = \"a text\"\nrepository = \"child\"\n")

	w.ok("story", "revise", own, file)
	w.ok("hold", own, "why")
	w.ok("unhold", own)
	w.ok("move", own, "blocked", "stop")
	if s := w.items()[own]; s.Title != "Better" || s.Step != "blocked" {
		t.Errorf("their own story is %+v", s)
	}
	lacks := "this needs the right change, and " + u.Username + " has it by none of their roles (writer); the right contribute holds only for the stories that they contribute to, and boss can add them to " + other
	refused := func(when string) {
		t.Helper()
		before := len(w.entries("", ""))
		for _, args := range [][]string{{"story", "revise", other, file}, {"hold", other, "why"}, {"move", other, "blocked", "stop"}, {"story", "contributor", other, "add", u.Username}} {
			w.refused(lacks, args...)
		}
		if after := len(w.entries("", "")); after != before {
			t.Errorf("%s: what was refused is in the ledger", when)
		}
	}
	refused("before they are added")

	w.refused("satelle COMMAND", "story", "contributor", other, "invite", u.Username)
	message := w.ok("message", "tell", other, "Let me work on it")
	w.env = session
	if out := w.ok("story", "contributor", other, "add", u.Username, "--for", message); !strings.Contains(out, u.Username+" contributes to "+other) {
		t.Errorf("whoever adds them is told %q", out)
	}
	w.env = env
	w.ok("hold", other, "why")
	w.refused("this needs the right change", "order", other)
	w.refused("this needs the right change", "story", "tag", other, "--add", "big")
	if out := w.ok("log", other); !strings.Contains(out, "claude as orchestrator") || !strings.Contains(out, "story.contributor-added "+u.Username+" for message "+message) || !strings.Contains(out, u.Username+" as writer") {
		t.Errorf("the ledger does not say who added them: %s", out)
	}
	w.env = session
	if out := w.ok("story", "contributor", other, "remove", u.Username); !strings.Contains(out, "nobody contributes to "+other) {
		t.Errorf("whoever takes them out is told %q", out)
	}
	w.env = env
	refused("after they are taken out")
}

func TestAQuestionThatNeedsNoStateGivesEachCallerOnlyWhatTheirRolesLetThemSee(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, "satelle.toml", "[people]", `[roles]
user = ["ask", "follow"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", fmt.Sprintf("%q = [\"owner\", \"editor\"]\n", u.Username), "")
	satelle, boss := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}, engine.Actor{Name: "boss", Kind: ledger.KindPerson}
	member := func(op, role string) {
		t.Helper()
		w.grow(func(g *grown, b *engine.Book) {
			g.must(b.Member(op, staff.Membership{Who: u.Username, Role: role}, satelle))
		})
	}
	member(staff.Joined, "user")
	trouble := ""
	w.grow(func(g *grown, b *engine.Book) {
		one := func(id string, by engine.Actor) {
			g.must(b.Create(id, engine.Created{Title: id, Text: "a text", Repository: "child"}, by))
			_, err := b.Tag([]string{id}, []string{"red"}, nil, "", engine.Client("claude", ""))
			g.must(err)
		}
		one("sto_own", g.by)
		one("sto_for", engine.Client("Claude for "+u.Username, u.Username))
		one("sto_other", boss)
		g.must(b.Troubled([]engine.Trouble{{Key: "lacks-tool quill", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing"}}, func(engine.Trouble) bool { return true }, satelle))
		trouble = g.events[len(g.events)-1].Subject
	})
	if trouble == "" {
		t.Fatal("the blocker has no number")
	}
	const events = `"events":{"where":{"id":{"min":1}},"give":["at","actor","did","item","evidence"]}`
	person := w.env
	sees := func(who string, env []string, want ...any) {
		t.Helper()
		w.env = env
		defer func() { w.env = person }()
		w.losesItsState()
		got := w.query(question(events))
		if form := w.keptForm(); form != "" {
			t.Errorf("for %s the state is made again", who)
		}
		items := got.of("events", "item")
		for _, id := range []any{"", trouble, "sto_own", "sto_for", "sto_other"} {
			if slices.Contains(items, id) != slices.Contains(want, id) {
				t.Errorf("%s gets the events of %v, and not those of %v", who, items, want)
				break
			}
		}
		if with := w.query(question(events + `,"stories":{}`)); !reflect.DeepEqual(got.Parts["events"], with.Parts["events"]) {
			t.Errorf("%s gets\n%v\nand with the state\n%v", who, got.Parts["events"], with.Parts["events"])
		}
	}
	all := []any{"", trouble, "sto_own", "sto_for", "sto_other"}
	w.refused("needs the right see", "query", "--server", question(`"stories":{}`))
	sees("a user", person, "sto_own", "sto_for")
	sees("an agent session", append(slices.Clone(person), "CLAUDECODE=1"), all...)
	sees("a script of a step", append(slices.Clone(person), "SATELLE_ITEM=sto_other"), all...)
	member(staff.Changed, "admin")
	sees("an admin", person, all...)
	w.refused("has not joined a server", "query", "--server", question(`"stories":{}`))
	for _, more := range [][]string{{"--follow"}, {"--wait", "1s"}} {
		w.refused("satelle COMMAND", append(append([]string{"query", "--server"}, more...), question(`"stories":{}`))...)
	}
	member(staff.Left, "")
	sees("somebody who left", person)
}
