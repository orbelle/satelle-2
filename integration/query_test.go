package integration

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAMachineAsksTheServerForWhatAStepOfAStoryNeeds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	lead, other := w.shared(w.newer, "items = 1")
	goOn := w.pauses("first")
	id := lead.raise("An ode", "Do it\nmake ode made | changed", `tags = ["mood:wet"]`)
	w.await("an agent works on the story", func() bool { return lead.status().workers() == 1 })
	lead.ok("message", "tell", id, "Look at the rhyme")
	goOn()
	type row struct {
		ID, Text, Step, Did, From string
		Tags                      []string
		Revision, Base            string
		Files                     []struct{ Path, To, Patch string }
		Evidence                  struct{ Gate, Verdict, Reason string }
	}
	var said struct {
		Parts map[string]struct{ Rows []json.RawMessage }
	}
	rows := func(part string) (all []row) {
		t.Helper()
		for _, text := range said.Parts[part].Rows {
			var r row
			if err := json.Unmarshal(text, &struct {
				*row
				ID any
			}{row: &r}); err != nil {
				t.Fatalf("%v: %s", err, text)
			}
			all = append(all, r)
		}
		return all
	}
	question := strings.ReplaceAll(`{"version":1,"parts":{"stories":{"where":{"id":"ID"}},"work":{"where":{"id":"ID"}},"messages":{"where":{"item":"ID"}},"events":{"where":{"item":"ID"}}}}`, `"ID"`, `"`+id+`"`)
	w.await("the server tells the other machine that the story is done", func() bool {
		said.Parts = nil
		out := other.ok("query", "--server", question)
		if err := json.Unmarshal([]byte(out), &said); err != nil {
			t.Fatalf("the server answers %s: %v", out, err)
		}
		stories := rows("stories")
		return len(stories) == 1 && stories[0].Step == "last"
	})
	if tags := rows("stories")[0].Tags; len(tags) != 1 || tags[0] != "mood:wet" {
		t.Errorf("the story has the tags %q", tags)
	}
	if work := rows("work"); len(work) != 1 || !strings.HasPrefix(work[0].Text, "Do it\n") || work[0].Revision == "" || work[0].Base == "" || !slices.ContainsFunc(work[0].Files, func(f struct{ Path, To, Patch string }) bool { return f.Path == "ode" && f.To != "" && f.Patch != "" }) {
		t.Errorf("the work of the story is %+v", work)
	}
	if messages := rows("messages"); len(messages) != 1 || messages[0].Text != "Look at the rhyme" {
		t.Errorf("the messages are %+v", messages)
	}
	did := map[string]int{}
	for _, e := range rows("events") {
		did[e.Did]++
		if e.Evidence.Gate == "neat" && e.Evidence.Verdict != "" && strings.Contains(e.Evidence.Reason, "it is so") {
			did["judged"]++
		}
	}
	if did["created"] != 1 || did["judged"] != 1 || did["moved"] < 2 {
		t.Errorf("the events of the story are %v", did)
	}
	said.Parts = nil
	out := other.ok("query", "--server", strings.ReplaceAll(`{"version":1,"parts":{"item":{"where":{"id":"ID"}},"applied":{}}}`, `"ID"`, `"`+id+`"`))
	if err := json.Unmarshal([]byte(out), &said); err != nil || len(said.Parts["item"].Rows) != 1 || len(said.Parts["applied"].Rows) != 1 {
		t.Fatalf("the server answers %s: %v", out, err)
	}
	var whole struct {
		State struct {
			ID, Text string
			Ended    bool
		}
	}
	if err := json.Unmarshal(said.Parts["item"].Rows[0], &whole); err != nil || whole.State.ID != id || !strings.HasPrefix(whole.State.Text, "Do it\n") || !whole.State.Ended {
		t.Errorf("the whole story is %s: %v", said.Parts["item"].Rows[0], err)
	}
	var inForce struct {
		Version string
		Commit  struct{ Source string }
	}
	if err := json.Unmarshal(said.Parts["applied"].Rows[0], &inForce); err != nil || inForce.Version == "" || inForce.Commit.Source == "" {
		t.Errorf("what is in force is %s: %v", said.Parts["applied"].Rows[0], err)
	}
}

func TestTheSameQuestionHasTheSameAnswerOnAPageForAnAIClientAndInTheTerminal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\n[steps.draft]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"bag\"\n" +
			"[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n[steps.sent]\nend = true\n[queues.post]\nworkflow = \"round\"\nstart = \"person\"\nmin = 1\n",
		"workflows/round.toml": "name = \"round\"\nstart = \"walk\"\n[steps.walk]\ncommand = \"look\"\npass = \"home\"\n[steps.home]\nend = true\ncarried = \"pass\"\n",
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]", 1),
	})
	m.works()
	orchestrator := *m
	orchestrator.env = append(slices.Clone(m.env), "CLAUDECODE=1")
	sent := m.raise("A letter", "Dear reader\nmake letter kind | kinder", `category = "letter"`)
	w.await("the letter is in the queue", func() bool {
		return m.log().times(sent, "moved", "draft") != 0
	})
	m.ok("start", "post")
	w.await("the letter is sent", func() bool { return m.ended(sent) })
	w.pauses("first")
	written := m.raise("An ode", "Do it\nmake ode made | changed")
	w.await("an agent works on the ode", func() bool { return m.status().workers() == 1 })
	held := m.raise("A song", "Sing it")
	m.ok("hold", held, "the choir is away")
	m.ok("message", "tell", held, "Look at the rhyme")
	asked := filepath.Join(m.home, "asked.toml")
	writeFile(t, asked, "kind = \"do\"\ntitle = \"Hire a choir\"\nreason = \"It costs money\"\nsteps = [\"Call them\"]\n")
	m.ok("ask", held, asked)
	orchestrator.ok("raise", "blocker", "The organ is broken")

	client := w.client()
	asks := map[string]any{"stories": map[string]any{}, "actions": map[string]any{}, "messages": map[string]any{}, "releases": map[string]any{}, "runs": map[string]any{}, "machines": map[string]any{}, "events": map[string]any{"where": map[string]any{"item": held}, "order": []string{"id"}}}
	type rows = []map[string]any
	read := func(text string) rows {
		t.Helper()
		var part struct{ Rows rows }
		if err := json.Unmarshal([]byte(text), &part); err != nil {
			t.Fatalf("%v: %s", err, text)
		}
		for _, row := range part.Rows {
			delete(row, "this")
			for name, value := range row {
				said := fmt.Sprint(value)
				if at, err := time.Parse(time.RFC3339Nano, said); err == nil {
					row[name] = at.Format(time.RFC3339)
				}
				if said == "" || said == "[]" || said == "<nil>" {
					delete(row, name)
				}
			}
		}
		return part.Rows
	}
	question, err := json.Marshal(map[string]any{"version": 1, "parts": asks})
	if err != nil {
		t.Fatal(err)
	}
	var terminal map[string]rows
	differs := "nothing was read"
	defer func() {
		if t.Failed() {
			t.Log(differs)
		}
	}()
	w.await("the client reads what the terminal reads", func() bool {
		var local struct{ Parts map[string]json.RawMessage }
		if err := json.Unmarshal([]byte(m.ok("query", string(question))), &local); err != nil {
			t.Fatal(err)
		}
		text, fault := client.call("read", map[string]any{"factories": []string{"trial"}, "detailed": true, "parts": asks})
		if fault {
			t.Fatal(text)
		}
		far := client.one(text).Parts
		terminal, differs = map[string]rows{}, ""
		for name := range asks {
			here, there := read(string(local.Parts[name])), read(string(far[name]))
			if terminal[name] = here; len(here) == 0 || !reflect.DeepEqual(here, there) {
				differs += fmt.Sprintf("%s in the terminal:\n%v\nfor the client:\n%v\n", name, here, there)
			}
		}
		return differs == ""
	})
	lists := func(part, path string, key func(row map[string]any) string, says func(row map[string]any) []string) {
		t.Helper()
		page := w.item("/f/trial/" + path).Body
		if n := strings.Count(page, `<tbody id="of-`); n != len(terminal[part]) {
			t.Errorf("%s shows %d %s, and the terminal %d", path, n, part, len(terminal[part]))
		}
		for _, row := range terminal[part] {
			_, said, _ := strings.Cut(page, `<tbody id="of-`+key(row)+`"`)
			said, _, _ = strings.Cut(said, "</tbody>")
			for _, want := range says(row) {
				if !strings.Contains(shown("<"+said), want) {
					t.Errorf("of the %s %v %s does not show %q:\n%s", part, row, path, want, shown("<"+said))
				}
			}
		}
	}
	text := func(row map[string]any, fields ...string) (all []string) {
		for _, field := range fields {
			all = append(all, fmt.Sprint(row[field]))
		}
		return all
	}
	itemRow := func(row map[string]any) string { return "s-" + text(row, "id")[0] }
	lists("stories", "stories?kind=story&ended=1", itemRow, func(row map[string]any) []string { return text(row, "title") })
	lists("releases", "stories?kind=task&ended=1&workflow=round", itemRow, func(row map[string]any) []string { return text(row, "id", "step") })
	lists("runs", "stories?show=running", func(row map[string]any) string { return "s-" + text(row, "item")[0] }, func(row map[string]any) []string { return text(row, "title", "step", "agent") })
	lists("machines", "machines", func(row map[string]any) string { return "machine-" + text(row, "id")[0] }, func(row map[string]any) []string { return text(row, "name", "short") })
	lists("actions", "needs", func(row map[string]any) string {
		if row["item"] == nil {
			return "trouble-" + text(row, "id")[0]
		}
		return "s-" + text(row, "item")[0]
	}, func(row map[string]any) []string {
		whose := map[string]string{"person": "operator", "orchestrator": "orchestrator"}[text(row, "for")[0]]
		return append(text(row, "id", "title", "kind"), whose)
	})
	for _, row := range slices.Concat(terminal["stories"], terminal["releases"]) {
		if at := text(row, "id", "step"); !w.pageShows(at[0], at[1]) {
			t.Errorf("the page of %s does not show it at %s", at[0], at[1])
		}
	}
	page := w.open("/f/trial/stories/" + held)
	for _, row := range terminal["messages"] {
		if want := text(row, "text")[0] + " waits for the orchestrator"; row["item"] != held || !strings.Contains(shown(page), want) {
			t.Errorf("the page of %s does not show %q:\n%s", held, want, shown(page))
		}
	}
	told := regexp.MustCompile(`(?s)<tr id="e(\d+)".*?</tr>`).FindAllStringSubmatch(page, -1)
	slices.Reverse(told)
	if len(told) != len(terminal["events"]) {
		t.Fatalf("the page of %s shows %d events, and the terminal %d", held, len(told), len(terminal["events"]))
	}
	for i, row := range terminal["events"] {
		if said := shown(told[i][0]); told[i][1] != text(row, "id")[0] || row["reason"] != nil && !strings.Contains(said, text(row, "reason")[0]) {
			t.Errorf("the page shows %q, and the terminal %v", said, row)
		}
	}
	if said := shown(w.open("/f/trial/stories/" + written)); !strings.Contains(said, "Runs now") {
		t.Errorf("the page of the story that an agent works on says:\n%s", said)
	}
}
