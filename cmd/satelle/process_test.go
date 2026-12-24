package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func newGoverned(t *testing.T, role string) *world {
	t.Helper()
	w := newWorld(t)
	w.write(w.path("workflows/wish.toml"), "name = \"wish\"\nstart = \"heard\"\n[steps.heard]\ncommand = \"validate\"\npass = \"granted\"\n[steps.granted]\nend = true\n[steps.denied]\nend = true\n")
	w.edit("workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"wish\"\ntaken = \"granted\"\ndeclined = \"denied\"\n\n[depends]")
	w.edit("workflows/substrate.toml", `start = "propose"`, "start = \"idea\"\nwaits = \"propose\"")
	w.edit("workflows/substrate.toml", "[steps.propose]", "[steps.idea]\n\n[steps.propose]")
	w.edit("workflows/substrate.toml", "[[route]]", "[[route]]\nfrom = [\"idea\"]\nto = \"propose\"\n\n[[route]]")
	w.edit("satelle.toml", "[people]", `[apply]
workflow = "substrate"
by = ["admin"]
manage = true

[roles]
developer = ["ask", "follow", "see", "change", "answer"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]
owner = []
editor = []

[people]
boss = ["admin"]`)
	w.edit("satelle.toml", `["owner", "editor"]`, `["owner", "editor", "`+role+`"]`)
	w.commit(w.factory, "Who starts a change")
	w.ok("apply")
	return w
}

func TestAProcessRequestIsRaisedListedTakenAndDeclinedInAShell(t *testing.T) {
	t.Parallel()
	const lead = `stories of workflow substrate are for those with the right manage`
	const how = `ask for the change with satelle request --process "TEXT"`
	file := func(w *world) string {
		path := filepath.Join(w.stage, "rule.toml")
		w.write(path, "title = \"One gate less\"\ncategory = \"substrate\"\nrepository = \"factory\"\n")
		return path
	}

	dev := newGoverned(t, "developer")
	for _, want := range []string{lead, how} {
		dev.refused(want, "story", "new", file(dev))
	}
	lines, _ := dev.requested("", "--process", "One gate less, please.")
	asked := lines[0]
	if out := dev.ok("process", "ls"); !strings.Contains(out, asked) || !strings.Contains(out, "One gate less, please.") {
		t.Errorf("process ls says %q", out)
	}
	if out := dev.ok("story", "show", asked); !strings.Contains(out, "waits for somebody with the right manage to take it up or decline it") {
		t.Errorf("story show says %q", out)
	}
	dev.refused("is a request about the process", "hold", asked, "why")
	dev.refused("the right manage", "process", "take", asked)
	dev.refused("the right manage", "process", "decline", asked, "no")

	boss := newGoverned(t, "admin")
	story := boss.raise(file(boss))
	boss.ok("story", "revise", story, file(boss))
	boss.ok("order", story)
	var ids []string
	for _, text := range []string{"One gate less.", "A softer pen.", "No more ink."} {
		lines, _ := boss.requested(text, "--process")
		ids = append(ids, lines[0])
	}
	var list []wanted
	boss.json(&list, "process", "ls")
	if len(list) != 3 || list[0].ID != ids[0] || list[0].Text != "One gate less." || list[0].By == "" {
		t.Errorf("process ls --json lists %+v", list)
	}
	taken := boss.ok("process", "take", ids[0], ids[1], "--title", "A lighter desk", "--text", "Both at once.", "--reason", "good ideas")
	id, _, _ := strings.Cut(taken, "\n")
	var s shown
	boss.json(&s, "story", "show", id)
	if s.Workflow != "substrate" || s.Title != "A lighter desk" || !strings.Contains(s.Text, "Both at once.") || !strings.Contains(s.Text, ids[0]+", asked by ") || !strings.Contains(s.Text, "A softer pen.") {
		t.Errorf("the story is %+v", s)
	}
	boss.refused("with a reason", "process", "decline", ids[2], " ")
	if out := boss.ok("process", "decline", ids[2], "we", "need", "it"); out != ids[2]+" was declined: we need it" {
		t.Errorf("process decline says %q", out)
	}
	if out := boss.ok("process", "ls"); out != "" {
		t.Errorf("process ls says %q after all three were settled", out)
	}
	if out := boss.ok("story", "show", ids[0]); !strings.Contains(out, id+" takes it up: good ideas; "+id+" is at idea") {
		t.Errorf("story show says %q", out)
	}
	if out := boss.ok("log", ids[1]); !strings.Contains(out, id) || !strings.Contains(out, "taking up "+ids[1]) || !strings.Contains(out, "good ideas") {
		t.Errorf("log says %q", out)
	}
	boss.env = append(boss.env, "CLAUDECODE=1")
	boss.refused(lead, "story", "new", file(boss))
	boss.refused(lead, "story", "revise", id, file(boss))
	boss.refused(lead, "move", id, "propose")
	boss.refused(lead, "order", id)
}
