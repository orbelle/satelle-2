package integration

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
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
