package main

import (
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAPersonInAShellDoesAndReadsWhatTheirRolesAllow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[people]", `[roles]
user = ["ask", "follow"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", `["owner", "editor"]`, `["user"]`)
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
	message := w.ok("message", "tell", other, "Please hold it")
	w.write(w.path("skills/more.md"), "more\n")
	w.commit(w.factory, "More")
	for _, c := range []struct {
		right string
		args  []string
	}{
		{"see", []string{"status"}},
		{"see", []string{"log"}},
		{"see", []string{"log", other}},
		{"see", []string{"story", "show", other}},
		{"change", []string{"move", own, "blocked", "stop"}},
		{"change", []string{"hold", own, "why"}},
		{"change", []string{"hold", other, "--for", message, "why"}},
		{"change", []string{"message", "answer", message, "I do"}},
		{"answer", []string{"reply", action, "done", "7"}},
		{"answer", []string{"claude", "install", "automode"}},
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
}
