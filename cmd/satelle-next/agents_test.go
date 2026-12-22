package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

func TestAnAgentThatMisbehavesEndsWhereTheWorkflowSaysWhileAnotherStoryFinishes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "agents.toml", `limit = "60s"`, `limit = "8s"`, "satelle.toml", "items = 4", "items = 8",
		"workflows/delivery.toml", `writes = ["**"]`, `writes = ["parts", "tests/*.sh"]`)
	well := w.story("Part well", part("well", "2", "2"))
	reasons := map[string]string{
		"ask":         "claude refused what the agent asked to do: Bash curl example.com",
		"hang":        "claude was stopped: the limit of 8s for one session ran out",
		"outside":     "the agent wrote outside what the step lets it write, and that was undone: locked/file",
		"silent":      "claude ended with no verdict that can be read",
		"outside-ask": "claude refused what the agent asked to do: Bash curl example.com (the step needs it); the agent wrote outside what the step lets it write, and that was undone: locked/file",
	}
	ids := map[string]string{}
	for how := range reasons {
		ids[how] = w.story("Part "+how, part(how, "1", "1")+"\nbehave "+how)
	}
	w.serve()
	w.at("done", well)
	for how, reason := range reasons {
		w.at("blocked", ids[how])
		lines := w.status().Person
		i := slices.IndexFunc(lines, func(l host.Line) bool { return l.Item == ids[how] })
		if i < 0 || !strings.Contains(lines[i].What, reason) || lines[i].Do != "move "+ids[how]+" STEP" {
			t.Errorf("status does not say why %s stopped: %+v", how, lines)
		}
		if text := w.ok("status"); !strings.Contains(text, reason) {
			t.Errorf("status does not hold %q:\n%s", reason, text)
		}
		want := []string{"plan", "code", "blocked"}
		if how == "outside" {
			want = []string{"plan", "code", "code", "code", "blocked"}
		}
		if got := w.moves(ids[how]); !slices.Equal(got, want) {
			t.Errorf("%s went %v", how, got)
		}
		if files := w.git(w.child, "ls-tree", "-r", "--name-only", "satelle/"+ids[how]); strings.Contains(files, "locked") {
			t.Errorf("the branch keeps what was written outside:\n%s", files)
		}
	}
	w.stop()
}

func TestAnAgentCannotAnswerForAPersonOrReportThroughTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	asked := w.story("Part asked", part("asked", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
	w.serve()
	w.until("the owner is asked", func() bool { return len(w.status().Person) == 1 })
	id := w.story("Part meddled", part("meddled", "2", "2")+"\nbehave meddle\nmove cancelled\ngate owner")
	w.until("the agent has tried", func() bool { return w.items()[id].Step == "approved" || w.items()[id].Step == "done" })
	said := w.read("meddled")
	for _, act := range []string{"answer", "move", "apply"} {
		if !strings.Contains(said, act+" is refused: this is an agent's session") {
			t.Errorf("%s was not refused to an agent:\n%s", act, said)
		}
	}
	if n := strings.Count(said, "answer is refused"); n != 3 || strings.Count(said, "\n") != 5 {
		t.Errorf("an answer without the marks of the session was refused %d times of 3:\n%s", n, said)
	}
	if n := len(w.entries(id, "requested")); n != 0 {
		t.Errorf("the agent asked for %d moves", n)
	}
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("answer is refused: this is a session of claude", "answer", asked, "owner", "yes", "sure")
	w.refused("apply is refused: this is a session of claude", "apply")
	w.refused("is for owner or orchestrator, and claude is not one", "move", asked, "cancelled")
	w.env = env
	w.ok("answer", asked, "owner", "yes", "I looked at it")
	w.at("done", asked, id)
	w.stop()
}

func TestTheAgentIsToldTheSkillTheStoryTheEvidenceAndTheFacts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part told", part("told", "9", "2"))
	w.serve()
	w.at("done", id)
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	second := false
	for _, file := range prompts {
		text := w.read("sessions/" + filepath.Base(file))
		if !strings.Contains(text, "- item: "+id) || !strings.Contains(text, "The child needs the part told.") {
			t.Errorf("%s", text)
		}
		if strings.HasPrefix(text, "Build what the story asks for, with its tests.") && strings.Contains(text, "gate unit failed") &&
			strings.Contains(text, "tests/told.sh fails") && strings.Contains(text, "/scripts/test") {
			second = true
		}
	}
	if len(prompts) != 5 || !second {
		t.Fatalf("%d prompts, and none tells the coder why the story came back", len(prompts))
	}
	for _, line := range strings.Split(w.read("notes"), "\n") {
		if strings.HasPrefix(line, "session grok") && !strings.HasSuffix(line, "/checkout") {
			t.Errorf("a reviewer did not work in a clean checkout: %s", line)
		}
		if strings.HasPrefix(line, "session claude") && !strings.HasSuffix(line, "/work/"+id) {
			t.Errorf("the coder did not work in the worktree: %s", line)
		}
	}
	w.stop()
}

func TestTwoStoriesAtOnceOnAMachineOfTwoAndNeverThree(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "items = 4", "items = 2")
	var ids []string
	for _, name := range []string{"a", "b", "c", "d"} {
		ids = append(ids, w.story("Part "+name, part(name, "1", "1")+"\npause 0.4"))
	}
	w.serve()
	w.until("one waits for room", func() bool {
		return slices.ContainsFunc(w.status().Waits, func(l host.Line) bool { return l.What == "this machine works on 2 of 2 items" })
	})
	w.at("done", ids...)
	most := 0
	open := map[string]int{}
	for line := range strings.Lines(w.read("notes")) {
		f := strings.Fields(line)
		switch f[0] {
		case "begin":
			open[f[1]]++
		case "end":
			if open[f[1]]--; open[f[1]] == 0 {
				delete(open, f[1])
			}
		}
		most = max(most, len(open))
	}
	if most != 2 {
		t.Fatalf("%d items were worked on at once", most)
	}
	w.stop()
}
