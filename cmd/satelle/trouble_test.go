package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestABlockerIsReadInStatusAndQueryAndInTheLogAfterItsEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("tools.toml"), toolOf("quill", "1.2", "https://tools.example/quill", "", ""))
	w.commit(w.factory, "The tools")
	w.ok("apply")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	const asks = `"actions":{"where":{"kind":["blocker","limit"]},"order":["id"]}`
	var row map[string]any
	w.until("a blocker names the story", func() bool {
		row = w.query(question(asks)).row("actions", "title", "tool quill 1.2: missing")
		return row != nil && row["kind"] == "blocker"
	})
	action := fmt.Sprint(row["id"])
	if fmt.Sprint(row["stops"]) != "["+id+"]" || row["for"] != "orchestrator" || row["by"] != "satelle" || row["since"] == nil || row["until"] != nil || row["item"] != "" || row["follows"] != "No machine can do the work that needs it" || !strings.Contains(row["reason"].(string), "quill is not on the PATH") {
		t.Errorf("the question gets %v", row)
	}
	text := w.ok("status")
	for _, want := range []string{action + ` +orchestrator +blocker: tool quill 1\.2: missing +\d+s\n`, `    No machine can do the work that needs it\n`, `quill is not on the PATH`, `    raised by satelle, since 20\d\d-`, `    stops ` + id + `\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
	if brief := w.brief(w.factory); !strings.Contains(brief, "- action "+action+", blocker: tool quill 1.2: missing") {
		t.Errorf("a session is not told of it:\n%s", brief)
	}
	w.script(w.path("runtime/tools/bin/quill"), "echo quill 1.2\n")
	w.until("the action leaves the list", func() bool { return len(w.query(question(asks)).Parts["actions"].Rows) == 0 })
	if left := w.status().Troubles; len(left) != 0 {
		t.Errorf("status still has %+v", left)
	}
	w.at("done", id)
	log := w.ok("log", action)
	for _, want := range []string{`raised (blocker|limit) for orchestrator: tool quill 1\.2: missing`, `ended blocker for orchestrator: tool quill 1\.2: missing +its cause is gone`} {
		if !regexp.MustCompile(want).MatchString(log) {
			t.Errorf("the log of %s does not say %q:\n%s", action, want, log)
		}
	}
	if list := w.entries(action, ""); len(list) < 2 || slices.ContainsFunc(list, func(e entry) bool { return e.Item != action }) {
		t.Errorf("the log of %s has %+v", action, list)
	}
	w.refused("there is no open action "+action+": its cause is gone", "reply", action, "done", "it is there")
}

func TestTheOrchestratorAsksTheOperatorAboutABlockerAndResolvesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("tools.toml"), toolOf("quill", "1.2", "https://tools.example/quill", "", ""))
	w.commit(w.factory, "The tools")
	w.ok("apply")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	const asks = `"actions":{"where":{"kind":["blocker","limit"]},"give":["id","kind","for","question","answered","resolved"]}`
	rows := func() []map[string]any { return w.query(question(asks)).Parts["actions"].Rows }
	w.until("a blocker is there", func() bool { return len(rows()) == 1 && rows()[0]["kind"] == "blocker" })
	action := fmt.Sprint(rows()[0]["id"])
	person := w.env
	session := append(slices.Clone(person), "CLAUDECODE=1")
	as := func(env []string, does func()) {
		w.env = env
		does()
		w.env = person
	}
	is := func(whose string) {
		t.Helper()
		if all := rows(); len(all) != 1 || fmt.Sprint(all[0]["id"]) != action || all[0]["for"] != whose {
			t.Fatalf("it is not once in the list as %s for %s: %v", action, whose, all)
		}
	}
	file := filepath.Join(w.stage, "question.toml")
	const head = "kind = \"do\"\ntitle = \"Buy a quill\"\nreason = \"none is left\"\n"
	as(session, func() {
		w.write(file, head)
		w.refused("a do has steps", "ask", action, file)
		w.write(file, head+"steps = [\"Go to the shop\"]\n")
		if said := w.ok("ask", action, file); said != action {
			t.Errorf("the question about %s is %s", action, said)
		}
	})
	is("person")
	w.inOrder(w.ok("status"), action, "operator", "blocker: tool quill 1.2: missing", "action "+action+", do: Buy a quill", "none is left", "1. Go to the shop", "satelle reply "+action+" done|cannot|back NOTE")
	w.contains(w.ok("reply", action, "done", "it is in the drawer"), "answered Buy a quill: done")
	is("orchestrator")
	const answered = `answered "Buy a quill" with done: it is in the drawer`
	w.contains(w.ok("status"), answered)
	w.contains(w.brief(w.factory), "- action "+action+", blocker: tool quill 1.2: missing: ", answered)
	as(session, func() { w.ok("action", "resolve", action, "put it on the shelf") })
	is("nobody")
	if status := w.ok("status"); !regexp.MustCompile(`resolved by .+, 20\d\d-.+: put it on the shelf; it stays until its cause is gone`).MatchString(status) {
		t.Errorf("status does not say what was done:\n%s", status)
	}
	as(session, func() { w.ok("ask", action, file) })
	is("person")
	w.script(w.path("runtime/tools/bin/quill"), "echo quill 1.2\n")
	w.until("the action leaves the list", func() bool { return len(rows()) == 0 })
	w.refused("there is no open action "+action+": its cause is gone", "reply", action, "done")
	w.at("done", id)
	w.inOrder(w.ok("log", action), "raised ", "asked do about blocker for operator: Buy a quill", "none is left", "answered "+action+" done (Buy a quill)", "it is in the drawer",
		"resolved blocker: tool quill 1.2: missing", "put it on the shelf", "asked do about", "ended blocker")
}

func TestTheScreenShowsABlockerWithItsNumberAndForWhomItIs(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views[0].Entries = []engine.Entry{
		engine.Trouble{ID: 412, Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Since: noon.Add(-time.Hour)}.Entry(),
		engine.Trouble{ID: 413, Kind: engine.KindLimit, For: engine.ForNobody, Title: "scribe: at its limit"}.Entry(),
	}
	rows, text := shownAt(t, s, 200, 24)
	for _, want := range []string{`412 +orchestrator +blocker: tool quill: missing +1h`, `413 +nobody +limit: scribe: at its limit`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
	if !slices.Contains(rows, "Actions 2") {
		t.Errorf("the heading does not count both:\n%s", text)
	}
	drawn := strings.Join(frame(s, noon, 200, 24), "\n")
	if strings.Contains(drawn, yellow+"orchestrator") || strings.Contains(drawn, yellow+"nobody") || strings.Contains(drawn, "Actions "+yellow) || strings.Contains(drawn, filepath.Join("stories", "412")) {
		t.Errorf("one is in the colour of the operator, or leads to a story:\n%q", drawn)
	}
}
