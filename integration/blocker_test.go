package integration

import (
	"encoding/json"
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestABlockerOfAnAgentIsAskedAboutAnsweredAndResolvedAndEnds(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{"satelle.toml": settings("trial", "") + fmt.Sprintf("%q = [\"reader\"]\n", u.Username)})
	m.works()
	orchestrator := *m
	orchestrator.env = append(slices.Clone(m.env), "CLAUDECODE=1")
	const wrong = "The account of the shop is closed"
	goOn := w.pauses("raised")
	writeFile(t, filepath.Join(w.stage, "does-first"), "\"$SATELLE\" raise blocker \""+wrong+"\" > /dev/null\nwhile test -e \"$STAGE/pause-raised\"; do sleep 0.1; done\n")
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")

	number := ""
	actions := func() (f found) {
		t.Helper()
		said := orchestrator.ok("query", `{"version":1,"parts":{"actions":{"give":["id","title","for"]}}}`)
		if err := json.Unmarshal([]byte(said), &f); err != nil {
			t.Fatalf("%v\n%s", err, said)
		}
		return f
	}
	waitsFor := func(whom string) bool {
		t.Helper()
		rows := actions().Parts.Actions.Rows
		for _, row := range rows {
			if len(rows) == 1 && row.Title == wrong && row.For == whom {
				number = fmt.Sprint(row.ID)
				return true
			}
		}
		return false
	}
	w.await("the orchestrator finds the blocker among the actions", func() bool { return waitsFor("orchestrator") })
	if said := orchestrator.ok("brief"); !strings.Contains(said, "- action "+number+", blocker: "+wrong) {
		t.Errorf("the brief does not name the blocker:\n%s", said)
	}
	w.await("the page Actions lists the blocker", func() bool { return strings.Contains(w.open("/f/trial/needs"), wrong) })

	file := filepath.Join(m.home, "question.toml")
	writeFile(t, file, "kind = \"do\"\ntitle = \"Open the account\"\nreason = \"The shop asks for a signature\"\nsteps = [\"Sign the form\"]\n")
	orchestrator.ok("ask", number, file)
	if !waitsFor("person") {
		t.Errorf("after the question the action does not wait for a person:\n%s", m.ok("status"))
	}
	if said := m.ok("status"); len(regexp.MustCompile(`(?m)^  `+number+` `).FindAllString(said, -1)) != 1 || !regexp.MustCompile(`(?s)\n  `+number+` +operator +blocker: `+wrong+`.*action `+number+`, do: Open the account\n`).MatchString(said) {
		t.Errorf("satelle status does not show the question once under the blocker:\n%s", said)
	}
	w.await("the page of the blocker shows the question", func() bool {
		return strings.Contains(shown(w.item("/f/trial/needs/"+number).Body), "Sign the form")
	})
	orchestrator.ok("action", "take-back", number, "a letter to the shop is enough")
	if !waitsFor("orchestrator") {
		t.Errorf("after the question was taken back the action does not wait for the orchestrator:\n%s", m.ok("status"))
	}
	w.await("the page of the blocker says that the question was taken back", func() bool {
		said := shown(w.item("/f/trial/needs/" + number).Body)
		return !strings.Contains(said, "Sign the form") && strings.Contains(said, "took the question back: a letter to the shop is enough")
	})
	orchestrator.ok("ask", number, file)
	if !waitsFor("person") {
		t.Errorf("asked anew the action does not wait for a person:\n%s", m.ok("status"))
	}

	m.ok("reply", number, "done", "it is open")
	if said := orchestrator.ok("brief"); !waitsFor("orchestrator") || !strings.Contains(said, `answered "Open the account" with done: it is open`) {
		t.Errorf("the orchestrator does not read the answer:\n%s", said)
	}
	orchestrator.ok("action", "resolve", number, "the shop sells again")
	if rows := actions().Parts.Actions.Rows; len(rows) != 0 {
		t.Errorf("after the end the query finds %+v", rows)
	}
	for _, list := range []string{"status", "brief"} {
		if said := orchestrator.ok(list); strings.Contains(said, wrong) {
			t.Errorf("after the end satelle %s still lists the blocker:\n%s", list, said)
		}
	}
	w.await("the page Actions no longer lists the blocker", func() bool { return !strings.Contains(w.open("/f/trial/needs"), wrong) })
	if m.ended(id) {
		t.Error("the story ended first, and the blocker with it")
	}
	if said := m.ok("log", number); !regexp.MustCompile(`(?s)raised blocker for orchestrator: ` + wrong + `.*asked do about blocker for operator: Open the account.*answered ` + number + ` done .*it is open.*resolved and ended.*the shop sells again`).MatchString(said) {
		t.Errorf("satelle log does not say what became of the blocker:\n%s", said)
	}
	goOn()
	w.await("the story ends", func() bool { return m.ended(id) })
	w.endedOnce(m.log(), id)
}
