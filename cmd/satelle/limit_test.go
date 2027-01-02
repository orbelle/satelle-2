package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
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
		return slices.ContainsFunc(w.status().Waits, func(l factory.Line) bool {
			return l.Item == id && !slices.ContainsFunc(said, func(s string) bool { return !strings.Contains(l.What, s) })
		})
	})
}

const spare = `[agents.spare]
program = "agy"
model = "spare-model"
family = "%s"
` + mayBeHeld + `

[agents.coder]`

func TestTheWorkOfAnAgentAtItsLimitIsDoneByItsFallback(t *testing.T) {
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
	anySession := func(prompt string) string {
		return regexp.MustCompile(`/sessions/[^/]+/`).ReplaceAllString(prompt, "/sessions/ID/")
	}
	same := anySession(strings.TrimSpace(strings.Replace(coder[0], "- attempt: 2\n", "- attempt: 3\n", 1)))
	if !slices.ContainsFunc(stood, func(prompt string) bool { return strings.HasPrefix(anySession(prompt), same+"\n") }) {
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

func TestAnAgentThatAnswersBeforeItsNamedEndGetsItsWorkBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", "[agents.coder]", fmt.Sprintf(spare, "gemini")+"\nfallback = \"spare\"\nagain = \"3s\"")
	w.limit("coder-model", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
	every := filepath.Join(w.stage, "pause-code")
	w.write(every, "")
	one := w.story("Part one", part("one", "2", "2"))
	held := filepath.Join(w.stage, "pause-"+one)
	w.serve()
	w.until("the fallback works on the first story", func() bool {
		return strings.Contains(w.read("notes"), "begin "+one+" agy") && len(w.asked("spare-model")) == 1
	})
	w.write(held, "")
	w.must(os.Remove(every))
	if out := w.ok("status"); !strings.Contains(out, cloud.AtLimit) {
		t.Errorf("status does not say that the agent is at its limit:\n%s", out)
	}
	w.unlimit("coder-model")
	w.until("status shows no limit", func() bool { return !strings.Contains(w.ok("status"), cloud.AtLimit) })
	if out := w.ok("log"); !strings.Contains(out, "limit.asked coder on ") || !strings.Contains(out, "limit.ended coder on ") {
		t.Errorf("the log does not say who asked and what ended the limit:\n%s", out)
	}
	if found, text := w.doctor(); !found["agent coder in child"].Works || strings.Contains(text, cloud.AtLimit) {
		t.Errorf("doctor says that it is at its limit:\n%s", text)
	}
	two := w.story("Part two", part("two", "2", "2"))
	w.at("done", two)
	did := func(id string) (agents []string, results int) {
		for _, e := range w.entries(id, "") {
			var said struct{ Agent, Gate string }
			if e.Step != "code" || e.Did != "started" && e.Did != "finished" {
				continue
			}
			w.must(json.Unmarshal(e.Evidence, &said))
			if e.Did == "started" && said.Agent != "" {
				agents = append(agents, said.Agent)
			}
			if e.Did == "finished" && said.Gate == "" {
				results++
			}
		}
		return agents, results
	}
	if agents, _ := did(two); !slices.Equal(agents, []string{"coder"}) {
		t.Errorf("the second story was given to %v", agents)
	}
	if agents, results := did(one); results != 0 || agents[len(agents)-1] != "spare" {
		t.Fatalf("the fallback does not work on the first story any more: %v, %d results", agents, results)
	}
	w.must(os.Remove(held))
	w.at("done", one)
	if agents, results := did(one); results != 1 || agents[len(agents)-1] != "spare" {
		t.Errorf("the first story was given to %v and has %d results", agents, results)
	}
	w.stop()
}

func TestAStandInCountsWithItsOwnFamily(t *testing.T) {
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

func TestAGateDoesNotUseAFallbackOfTheFamilyOfTheAuthor(t *testing.T) {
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

func TestAnItemWaitsForTheFirstLimitToEndAndTakesNoPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1",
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

func TestStatusSaysHowLongIsLeftOfTheWaitForAnAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "skill = \"plan\"", "skill = \"plan\"\nagent_wait = \"1h\"")
	w.limit("planner-model", "2h")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.waits(id, "agent planner is at its limit until ", ", and 59m", " is left of its agent_wait")
	w.stop()
}
