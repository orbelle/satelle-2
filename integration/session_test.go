package integration

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const asksWhichInk = "#!/bin/sh\nset -eu\nif [ -z \"${SATELLE_REPLY:-}\" ]; then\n\tcat \"$SATELLE_FACTORY/.satelle/scripts/choice.toml\" > \"$SATELLE_ACTION\"\n\texit 0\nfi\n" +
	"echo \"answer $SATELLE_REPLY: $SATELLE_REPLY_NOTE\" > added\ngit add added\ngit commit -q -m added\n"

const whichInk = "kind = \"decide\"\ntitle = \"Which ink\"\nreason = \"Both cost money\"\n[[options]]\ntitle = \"Black\"\nfollows = \"It is dear\"\n[[options]]\ntitle = \"Blue\"\nfollows = \"It fades\"\nrecommended = true\n"

type found struct {
	Last  json.RawMessage
	Parts struct {
		Actions struct {
			Rows []struct {
				ID               int
				Item, Title, For string
			}
		}
	}
}

func TestAnOrchestratorsSessionHearsWhatWaitsAndAnswersItAtTheTerminal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"satelle.toml":        settings("trial", "items = 1") + "[actions]\nfirst = \"orchestrator\"\n[session]\ngone_after = \"1h\"\n",
		"scripts/add":         asksWhichInk,
		"scripts/choice.toml": whichInk,
	})
	m.serve()
	lack := m.lackIsListed()
	goOn := w.pauses("first")
	session := *m
	session.env = append(slices.Clone(m.env), "CLAUDECODE=1")
	hearsNothing := func(when string) {
		t.Helper()
		said := session.ok("brief")
		_, waiting, waits := strings.Cut(said, "Waits for the orchestrator")
		if !strings.Contains(said, "Satelle factory trial") || waits != (lack != 0) || waits && !strings.HasPrefix(waiting, fmt.Sprintf(": %d\n", lack)) {
			t.Errorf("%s the brief says:\n%s", when, said)
		}
	}
	read := func(line string) (f found) {
		t.Helper()
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			t.Fatalf("%v\n%s", err, line)
		}
		return f
	}

	if s := m.status().Session; s.There || s.Heard != nil {
		t.Errorf("before its first command the status says of the session %+v", s)
	}
	hearsNothing("before anything is raised")
	const actions = `"parts":{"actions":{"give":["item","title"]}}`
	before := read(session.ok("query", `{"version":1,`+actions+`}`))
	waits := testutil.Start(t, session.command("query", "--wait", "1h", `{"version":1,"after":`+string(before.Last)+`,`+actions+`}`))
	id := session.raise("A letter", "Dear reader\nmake letter kind | kinder")
	w.await("an agent works on the story", func() bool { return m.status().workers() == 1 })
	if waits.Ended() {
		t.Fatalf("the wait ended while nothing waits:\n%s", waits.Said())
	}
	if s := m.status().Session; !s.There || s.Heard == nil {
		t.Errorf("while the session waits the status says of it %+v", s)
	}
	goOn()
	w.await("the wait ends", waits.Ended)
	w.endsWell(waits)
	rows := read(waits.Said()).Parts.Actions.Rows
	if len(rows) != 1 || rows[0].Item != id || rows[0].Title != "Which ink" {
		t.Fatalf("the wait ended with:\n%s", waits.Said())
	}
	number := fmt.Sprint(rows[0].ID)
	if said := session.ok("brief"); !strings.Contains(said, fmt.Sprintf("Waits for the orchestrator: %d\n- ", 1+lack)+id+" second: A letter: action "+number+", decide: Which ink") {
		t.Errorf("the brief does not name the action:\n%s", said)
	}
	session.ok("reply", number, "2", "it is cheap")
	w.await("the story ends", func() bool { return m.ended(id) })
	hearsNothing("after the answer")
	if said := m.ok("log", id); !regexp.MustCompile(`claude .*replied `+number+` 2`).MatchString(said) || !strings.Contains(said, "it is cheap") {
		t.Errorf("satelle log does not say what the session answered, and why:\n%s", said)
	}
	w.endedOnce(m.log(), id)
	w.stop(m.serving)
	m.serve()
	w.await("serve runs again", func() bool { return m.status().Serving })
	if s := m.status().Session; !s.There {
		t.Errorf("after a restart of serve the status says of the session %+v", s)
	}
}
