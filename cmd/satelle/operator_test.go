package main

import (
	"encoding/json"
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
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
	for _, want := range []string{fmt.Sprintf("\n    action %d, decide: Which part\n    both cost money\n", open.ID), "\n    1: the red one: it is dear\n",
		"\n    2: the blue one: it is slow (recommended)\n", fmt.Sprintf("\n    satelle reply %d 1|2|none|back NOTE", open.ID)} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	if !regexp.MustCompile(`\nActions \d+\n(?:    .*\n|  \S.*\n)*?  ` + id + `  plan +.*Part asked .*\n    action ` + fmt.Sprint(open.ID) + `, decide`).MatchString(said) {
		t.Errorf("status does not list the item under Actions:\n%s", said)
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

func TestAnOperatorDecidesAndTheStoryEnds(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	u, err := user.Current()
	w.must(err)
	f := w.small("small", oneCommand, "satelle.toml", fmt.Sprintf("name = \"small\"\n[machine]\nitems = 1\n[people]\n%q = []\n", u.Username))
	t.Cleanup(func() {
		if f.serving != nil {
			f.kill()
		}
	})
	f.script(f.path("scripts/small"), `echo "$SATELLE_REPLY $SATELLE_REPLY_NOTE" >> "$STAGE/given"
case $SATELLE_REPLY in
"") cat > "$SATELLE_ACTION" <<'END'
kind = "decide"
title = "Which colour"
reason = "it is a matter of taste"
[[options]]
title = "Red"
follows = "it is seen"
recommended = true
[[options]]
title = "Blue"
follows = "it is calm"
END
;;
2) cat > "$SATELLE_ACTION" <<'END'
kind = "do"
title = "Open an account"
reason = "only a person can sign"
steps = ["Sign the form"]
value = "the number of the account"
END
;;
done) grep -q "Open an account" "$SATELLE_ASKED" ;;
*) exit 1 ;;
esac
`)
	f.commit(f.factory, "Ask")
	f.ok("apply")
	f.ok("login", server.URL)
	f.ok("join", "--no-service")
	f.serve()
	id := f.story("A part", "a text", "")

	reads := func(title string) (open host.Action) {
		t.Helper()
		f.until("status lists "+title, func() bool {
			for _, a := range f.status().Actions {
				if a.Item == id && a.Title == title {
					open = a
				}
			}
			return open.ID != 0
		})
		f.tells(f.ok("status"), "\nActions 1\n  "+id+"  ", fmt.Sprintf("\n    action %d, %s: %s\n", open.ID, open.Kind, title))
		return open
	}
	f.ok("reply", fmt.Sprint(reads("Which colour").ID), "2", "the calm one")
	account := fmt.Sprint(reads("Open an account").ID)
	f.refused("the number of the account", "reply", account, "done")
	f.ok("reply", account, "done", "7731")
	f.end(id)
	if got := f.read("given"); got != " \n2 the calm one\ndone 7731\n" {
		t.Errorf("the script was given %q", got)
	}
	var did []string
	f.until("the server holds the ledger", func() bool {
		server.mu.Lock()
		defer server.mu.Unlock()
		did = nil
		for _, e := range server.events["small"] {
			if e.Subject == id && (e.Operation == "engine.asked" || e.Operation == "engine.replied") {
				did = append(did, e.Operation+" "+e.Actor)
			}
		}
		return len(did) == 4
	})
	if want := []string{"engine.asked satelle", "engine.replied " + u.Username, "engine.asked satelle", "engine.replied " + u.Username}; !slices.Equal(did, want) {
		t.Errorf("the server holds %q", did)
	}
	f.stop()
}
