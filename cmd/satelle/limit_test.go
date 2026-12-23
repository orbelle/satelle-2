package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
)

func (w *world) limit(model, until string) {
	w.t.Helper()
	w.write(filepath.Join(w.stage, "limits", model), until)
}

func (w *world) unlimit(model string) {
	w.t.Helper()
	w.must(os.Remove(filepath.Join(w.stage, "limits", model)))
}

func (w *world) asked(model string) (prompts []string) {
	w.t.Helper()
	files, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.args"))
	w.must(err)
	for _, file := range files {
		name := "sessions/" + filepath.Base(file)
		if strings.Contains(w.read(name), "\n"+model+"\n") {
			prompts = append(prompts, w.read(strings.TrimSuffix(name, ".args")+".prompt"))
		}
	}
	return prompts
}

func (w *world) waits(id string, said ...string) {
	w.t.Helper()
	w.until(fmt.Sprintf("%s waits: %q", id, said), func() bool {
		return slices.ContainsFunc(w.status().Waits, func(l host.Line) bool {
			return l.Item == id && !slices.ContainsFunc(said, func(s string) bool { return !strings.Contains(l.What, s) })
		})
	})
}

const spare = `[agents.spare]
program = "agy"
model = "spare-model"
family = "%s"
limit = "50s"

[agents.coder]`

func TestAC2TheWorkOfAnAgentAtItsLimitIsDoneByItsFallback(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "gemini")+"\nfallback = \"spare\"",
		"workflows/delivery.toml", "fail = \"code\"\nhold = { rounds = 3, to = \"blocked\" }", "fail = \"code\"\nhold = { rounds = 1, to = \"blocked\" }")
	until := time.Now().Add(time.Hour).Truncate(time.Second)
	w.limit("coder-model", fmt.Sprint(until.Unix()))
	one := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", one)
	two := w.story("Part two", part("two", "2", "2"))
	w.at("done", two)
	coder, stood := w.asked("coder-model"), w.asked("spare-model")
	if len(coder) != 1 || len(stood) != 2 {
		t.Fatalf("the agent was asked %d times and its fallback %d times", len(coder), len(stood))
	}
	same := strings.Replace(coder[0], "- attempt: 2\n", "- attempt: 3\n", 1)
	if !slices.Contains(stood, same) {
		t.Errorf("the fallback was not given the same work:\n%s\nbut\n%s", coder[0], strings.Join(stood, "\n"))
	}
	if n := len(w.entries("", "limited")); n != 1 {
		t.Errorf("%d limits are recorded", n)
	}
	for _, id := range []string{one, two} {
		found := false
		for _, e := range w.entries(id, "started") {
			var said struct{ Agent, Model, Family, For, Reason string }
			w.must(json.Unmarshal(e.Evidence, &said))
			if said.Agent == "" {
				continue
			}
			if said.Model == "" {
				t.Errorf("the model of %s is not recorded", said.Agent)
			}
			if said.For != "" {
				found = said.Agent == "spare" && said.Model == "spare-model" && said.Family == "gemini" && said.For == "coder" &&
					strings.Contains(said.Reason, "agent coder is at its limit until "+until.Format(time.RFC3339)) && strings.Contains(said.Reason, "You've hit your 5-hour limit")
			}
		}
		if !found {
			t.Errorf("the ledger does not say who stood in for whom and why in %s", id)
		}
	}
	w.stop()
}

func TestAC6AStandInCountsWithItsOwnFamily(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "grok")+"\nfallback = \"spare\"")
	w.limit("coder-model", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("blocked", id)
	if why := w.status().Person[0].What; !strings.Contains(why, "asks for another model family than grok") {
		t.Fatal(why)
	}
	w.stop()
}

func TestAC6AGateDoesNotUseAFallbackOfTheFamilyOfTheAuthor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "claude"),
		"agents.toml", "at_once = 2", "at_once = 2\nagain = \"1h\"\nfallback = \"spare\"")
	w.limit("reviewer-model", "")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.waits(id, "agent reviewer is at its limit until ", "its fallback spare is of the family claude, which did the work")
	if n := len(w.asked("spare-model")); n != 1 || w.items()[id].Step != "approval" {
		t.Fatalf("the fallback was asked %d times, and the story is at %s", n, w.items()[id].Step)
	}
	w.stop()
}

func TestAC7AnItemWaitsForTheFirstLimitToEndAndTakesNoPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "items = 4", "items = 1",
		"agents.toml", "[agents.coder]", fmt.Sprintf(spare, "gemini"),
		"agents.toml", "model = \"planner-model\"", "model = \"planner-model\"\nfallback = \"spare\"",
		"agents.toml", "at_once = 2", "at_once = 2\nagain = \"6s\"")
	w.limit("planner-model", "1h")
	w.limit("spare-model", "12s")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.waits(id, "agent planner is at its limit until ", "and its fallback spare until ")
	w.unlimit("spare-model")
	text := w.story("An article", "Write it.\nmake attachments/a x | x", `category = "article"`)
	w.until("the other story is worked on", func() bool { return len(w.entries(text, "started")) != 0 })
	if step := w.items()[id].Step; step != "plan" {
		t.Fatalf("the first story is at %s before a limit ended", step)
	}
	w.limit("reviewer-model", "")
	w.waits(id, "agent reviewer is at its limit until ")
	w.unlimit("reviewer-model")
	w.at("done", id)
	if n := len(w.asked("planner-model")); n != 1 {
		t.Errorf("the planner was asked %d times before its limit ended", n)
	}
	w.stop()
}

func TestAC4StatusSaysHowLongIsLeftOfTheWaitForAnAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "skill = \"plan\"", "skill = \"plan\"\nagent_wait = \"1h\"")
	w.limit("planner-model", "2h")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.waits(id, "agent planner is at its limit until ", ", and 59m", " is left of its agent_wait")
	w.stop()
}
