package main

import (
	"encoding/json"
	"fmt"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

const (
	asking = `asks-plan {"kind":"decide","title":"Which part","reason":"both cost money","options":[{"title":"the red one","follows":"it is dear"},{"title":"the blue one","follows":"it is slow","recommended":true}]}`
	toCopy = "kind = \"do\"\ntitle = \"Run the script\"\nreason = \"it needs a hand\"\nsteps = [\"Copy it\", \"Look at it\"]\nlinks = [\"https://example.com/pull/7\"]\ncommand = \"\"\"\nmake one\nmake two\"\"\"\nvalue = \"the number\"\n"
)

func (w *world) action(id string) (found host.Action) {
	w.t.Helper()
	w.until("the operator is asked about "+id, func() bool {
		for _, a := range w.status().Actions {
			if a.Item == id {
				found = a
			}
		}
		return found.ID != 0
	})
	return found
}

func TestAnAgentAsksAndGoesOnWithTheAnswerOfTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "items = 4", "items = 1")
	id := w.story("Part asked", part("asked", "2", "2")+"\n"+asking)
	w.serve()
	open := w.action(id)
	if open.Kind != "decide" || open.Title != "Which part" || open.Step != "plan" || open.By != "planner" || len(open.Options) != 2 {
		t.Errorf("status lists %+v", open)
	}
	other := w.story("Part other", part("other", "2", "2"))
	w.at("done", other)
	s, said := w.status(), w.ok("status")
	if slices.ContainsFunc(slices.Concat(s.Waits, s.Person, s.Runs, s.Places), func(l host.Line) bool { return l.Item == id }) {
		t.Errorf("the item is listed again: %+v", s)
	}
	for _, want := range []string{"\nactions for the operator\n  " + fmt.Sprint(open.ID) + "  Which part  " + id + "  decide  for ", "\n    1: the red one: it is dear\n",
		"\n    2: the blue one: it is slow (recommended)\n", fmt.Sprintf("\n    satelle reply %d 1|2|none|back NOTE", open.ID)} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	w.ok("reply", fmt.Sprint(open.ID), "2", "take", "the", "slow", "one")
	w.at("done", id)
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	told := 0
	for _, file := range prompts {
		text := w.read("sessions/" + filepath.Base(file))
		if strings.Contains(text, "- item: "+id) && strings.Contains(text, "title = 'Which part'") && strings.Contains(text, "- answer of the operator: 2: the blue one\n") &&
			strings.Contains(text, "- note of the operator: take the slow one\n") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("%d sessions were told the answer", told)
	}
	u, err := user.Current()
	w.must(err)
	asked, replied := w.entries(id, "asked"), w.entries(id, "replied")
	var did struct {
		ID           uint64
		Answer, Note string
	}
	if len(asked) != 1 || len(replied) != 1 {
		t.Fatalf("the ledger holds %+v and %+v", asked, replied)
	}
	w.must(json.Unmarshal(replied[0].Evidence, &did))
	if !strings.Contains(string(asked[0].Evidence), `"planner"`) || replied[0].Actor != u.Username || did.ID != open.ID || did.Answer != "2" || did.Note != "take the slow one" {
		t.Errorf("the ledger holds %s and %+v by %s", asked[0].Evidence, did, replied[0].Actor)
	}
	log := w.ok("log", id)
	for _, want := range []string{"asked decide by planner: Which part", fmt.Sprintf("replied %d 2", open.ID), "take the slow one"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log does not say %q:\n%s", want, log)
		}
	}
	w.stop()
}

func TestOnlyTheOperatorRepliesAndNoStepAsksThroughTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part held", part("held", "2", "2"))
	file, bad := filepath.Join(w.stage, "action.toml"), filepath.Join(w.stage, "bad.toml")
	w.write(file, toCopy)
	w.write(bad, "kind = \"do\"\ntitle = \"t\"\nreason = \"r\"\n")
	env := w.env
	for who, marks := range map[string][]string{"an agent's session": {"SATELLE_SESSION=x"}, "the script of a gate": {"SATELLE_ITEM=" + id, "SATELLE_GATE=unit"}, "a script that Satelle runs": {"SATELLE_ITEM=" + id}} {
		w.env = append(slices.Clone(env), marks...)
		w.refused("ask is refused: this is "+who, "ask", id, file)
		w.refused("reply is refused: this is "+who, "reply", "1", "done")
	}
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("a do has steps", "ask", id, bad)
	if n := len(w.entries(id, "asked")); n != 0 {
		t.Fatalf("%d actions are in the ledger", n)
	}
	action := w.ok("ask", id, file)
	w.refused("reply is refused: this is a session of claude", "reply", action, "done", "7")
	w.env = env
	said := w.ok("status")
	want := "    it needs a hand\n    1. Copy it\n    2. Look at it\n    https://example.com/pull/7\n    to copy:\n    make one\n    make two\n    give back in the note: the number\n    satelle reply " + action + " done|cannot|back NOTE"
	if !strings.Contains(said, want) {
		t.Errorf("status does not say\n%s\nbut\n%s", want, said)
	}
	w.refused("asks for a value", "reply", action, "done")
	w.refused("satelle COMMAND", "reply", "x", "done")
	w.ok("reply", action, "done", "7")
	if len(w.status().Actions) != 0 {
		t.Error("the action is still open")
	}
}
