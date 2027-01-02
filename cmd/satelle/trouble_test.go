package main

import (
	"fmt"
	"os"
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
	for _, want := range []string{action + ` +orchestrator +blocker: tool quill 1\.2: missing +\d+[sm]\n`, `    No machine can do the work that needs it\n`, `quill is not on the PATH`, `    raised by satelle, since 20\d\d-`, `    stops ` + id + `\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
	if brief := w.brief(w.factory); !strings.Contains(brief, "- action "+action+", blocker: tool quill 1.2: missing") {
		t.Errorf("a session is not told of it:\n%s", brief)
	}
	w.script(w.path("runtime/tools/bin/quill"), "echo quill 1.2\n")
	w.until("the action leaves the list", func() bool {
		return w.query(question(asks)).row("actions", "title", "tool quill 1.2: missing") == nil
	})
	if left := w.status().Troubles; slices.ContainsFunc(left, func(t engine.Trouble) bool { return fmt.Sprint(t.ID) == action }) {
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
	const asks = `"actions":{"where":{"kind":["blocker","limit"]},"give":["id","title","kind","for","question","answered","resolved"]}`
	listed := func() (blocker map[string]any, rows []map[string]any) {
		a := w.query(question(asks))
		return a.row("actions", "title", "tool quill 1.2: missing"), a.Parts["actions"].Rows
	}
	var blocker map[string]any
	w.until("a blocker is there", func() bool {
		found, rows := listed()
		blocker = found
		return len(rows) == 1 && blocker["kind"] == "blocker"
	})
	action := fmt.Sprint(blocker["id"])
	person := w.env
	session := append(slices.Clone(person), "CLAUDECODE=1")
	as := func(env []string, does func()) {
		w.env = env
		does()
		w.env = person
	}
	is := func(whose string) {
		t.Helper()
		if row, all := listed(); len(all) != 1 || fmt.Sprint(row["id"]) != action || row["for"] != whose {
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
	w.until("the action leaves the list", func() bool {
		row, all := listed()
		return row == nil && len(all) == 0
	})
	w.refused("there is no open action "+action+": its cause is gone", "reply", action, "done")
	w.at("done", id)
	w.inOrder(w.ok("log", action), "raised ", "asked do about blocker for operator: Buy a quill", "none is left", "answered "+action+" done (Buy a quill)", "it is in the drawer",
		"resolved blocker: tool quill 1.2: missing", "put it on the shelf", "asked do about", "ended blocker")
}

func (w *world) says(text string, wants ...string) {
	w.t.Helper()
	for _, want := range wants {
		if !regexp.MustCompile(want).MatchString(text) {
			w.t.Errorf("it does not say %q:\n%s", want, text)
		}
	}
}

const raisedOnes = `"actions":{"where":{"kind":["blocker","limit"]},"order":["id"]}`

func TestAnAgentRaisesALimitAndFinishesItsWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pause := filepath.Join(w.stage, "pause-raised")
	w.write(pause, "")
	id := w.story("Part slow", part("slow", "2", "2")+"\nbehave raise\nwrong The tests take an hour\nmends a faster disk")
	w.serve()
	w.until("the agent was told", func() bool { _, err := os.Stat(filepath.Join(w.stage, "raised")); return err == nil })
	action := strings.TrimSpace(w.read("raised"))
	if !regexp.MustCompile(`^\d+$`).MatchString(action) {
		t.Fatalf("the agent was told %q", action)
	}
	step := w.items()[id].Step
	w.says(w.ok("status"), action+` +orchestrator +limit: The tests take an hour +\d+[sm]\n`, `    slows `+id+`\n    raised by coder at step `+step+` of `+id+`, 20\d\d-.*\n    what would mend it: a faster disk\n`)
	w.says(w.brief(w.factory), `- action `+action+`, limit: The tests take an hour: what would mend it: a faster disk`)
	row := w.query(question(raisedOnes)).row("actions", "title", "The tests take an hour")
	if row == nil || fmt.Sprint(row["id"]) != action || row["for"] != "orchestrator" || row["by"] != "coder" || fmt.Sprint(row["stops"]) != "["+id+"]" {
		t.Fatalf("the question gets %v", row)
	}
	said, _ := row["raised"].([]any)
	if len(said) != 1 {
		t.Fatalf("it was raised by %v", row["raised"])
	}
	if by := said[0].(map[string]any); by["as"] != "agent" || by["by"] != "coder" || by["item"] != id || by["step"] != step || by["mends"] != "a faster disk" {
		t.Errorf("it was raised by %v", by)
	}
	w.must(os.Remove(pause))
	w.at("done", id)
	w.until("the action ends with its story", func() bool { return len(w.query(question(raisedOnes)).Parts["actions"].Rows) == 0 })
	w.says(w.ok("log", action), `raised limit for orchestrator: The tests take an hour +raised by coder at step `+step+` of `+id+`: The tests take an hour; what would mend it: a faster disk; slows `+id, `ended limit for orchestrator: The tests take an hour +`+id+` ended`)
	if n := len(w.entries(id, "asked")); n != 0 {
		t.Errorf("the work ended with an action %d times", n)
	}
	w.stop()
}

func TestASessionRaisesABlockerAboutAStoryAndOneAboutTheFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	w.env = append(w.env, "CLAUDECODE=1")
	w.refused("a blocker is raised with what is wrong, and this says nothing", "raise", "blocker", "--story", id, " ")
	w.refused(`"wish" is neither`, "raise", "wish", "No quill")
	about := strings.TrimSpace(w.ok("raise", "blocker", "--story", id, "No quill\nThe shop is shut"))
	factory := strings.TrimSpace(w.ok("raise", "limit", "--mends", "a second machine", "One machine is slow"))
	if again := strings.TrimSpace(w.ok("raise", "limit", "--story", id, "--same", factory, "It waits for a place")); again != factory {
		t.Errorf("what joined %s is %s", factory, again)
	}
	w.says(w.ok("status"),
		about+` +orchestrator +blocker: No quill +\d+[sm]\n`, `    The shop is shut\n    stops `+id+`\n    raised by the orchestrator, claude, 20\d\d-`,
		factory+` +orchestrator +limit: One machine is slow +\d+[sm]\n`, `what would mend it: a second machine\n    raised by the orchestrator, claude, .*\n    It waits for a place\n`)
	w.says(w.ok("log", factory), `claude .*raised limit for orchestrator: One machine is slow +raised by the orchestrator, claude: One machine is slow; what would mend it: a second machine`,
		`claude .*joined limit for orchestrator: One machine is slow +raised by the orchestrator, claude: It waits for a place; slows `+id)
	rows := w.query(question(raisedOnes)).Parts["actions"].Rows
	if len(rows) != 2 || fmt.Sprint(rows[0]["stops"]) != "["+id+"]" || rows[0]["for"] != "orchestrator" || len(rows[1]["raised"].([]any)) != 2 {
		t.Errorf("the question gets %v", rows)
	}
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

func TestAStoryPutOffThreeTimesIsListedForTheOperatorWhoAnswersIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Later", "a text")
	w.ok("hold", id, "no", "money")
	w.serve()
	action := ""
	w.until("the hold is an action", func() bool {
		for _, t := range w.status().Troubles {
			if slices.Equal(t.Items, []string{id}) {
				action = fmt.Sprint(t.ID)
			}
		}
		return action != ""
	})
	w.contains(w.brief(w.factory), "- action "+action+", limit: "+id+": nothing moves it: next: satelle unhold "+id+"; ")
	until := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	at, local := until.Format(time.RFC3339), until.Local().Format(time.DateTime)
	person := w.env
	w.env = append(slices.Clone(person), "CLAUDECODE=1")
	w.refused("closed only by a move, an end, or an answer with a reason and a time: next: satelle unhold "+id, "action", "resolve", action, "no", "paper")
	w.refused("is not a time such as", "action", "resolve", action, "--until", "soon", "no", "paper")
	for _, reason := range []string{"no paper", "no ink"} {
		w.contains(w.ok("action", "resolve", action, "--until", at, reason), "is closed until "+local)
	}
	w.says(w.ok("status"), `(?s)\nActions 1\n  `+action+` +nobody .*it is closed until `+local)
	w.contains(w.ok("action", "resolve", action, "no light", "--until", at), "it is with the operator now")
	w.refused("is answered by the operator", "action", "resolve", action, "--until", at, "no quill")
	w.env = person
	w.says(w.ok("status"), `(?s)\nPut off three times, for the operator 1\n  `+action+` +operator +limit: `+id+`: nothing moves it .*    next: satelle unhold `+id+`; .*    `+id+
		` has come no nearer to its end for \d+[sm]\n.*until `+local+`: no paper\n.*: no ink\n    put off by [^\n]*, until `+local+`: no light\n    satelle action resolve `+action+` --until TIME REASON\n`)
	w.contains(w.ok("action", "resolve", action, "--until", at, "it", "is", "ordered"), "is closed until "+local)
	if out := w.ok("status"); strings.Contains(out, "Put off three times") {
		t.Errorf("once the operator answered it is still listed:\n%s", out)
	}
	w.inOrder(w.ok("log", action), "raised ", "put off limit: "+id+": nothing moves it until "+local, "no paper", "no ink", "until "+local+" and it went to the operator", "no light", "put off limit", "it is ordered")
}
