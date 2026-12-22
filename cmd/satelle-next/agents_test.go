package main

import (
	"bytes"
	"os"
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

func TestASecretIsInNothingThatIsWritten(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-value-1234"
	w := newWorld(t, "scripts/scope", "changed=", "echo \"$TRIAL_TOKEN\"\nexit 0\nchanged=")
	w.env = append(w.env, "TRIAL_TOKEN="+secret)
	id := w.story("Part one", part("one", "2", "2")+"\nbehave leak\nthe token is "+secret)
	w.serve()
	w.at("done", id)
	stopped := w.story("Part two", part("two", "2", "2"))
	w.stop()
	w.run("move", stopped, "blocked", "it holds", secret)
	hidden := w.ok("log", id)
	if !strings.Contains(hidden, "the token is [hidden]") || !strings.Contains(hidden, "finished scope passed") {
		t.Fatalf("the test leaked nothing:\n%s", hidden)
	}
	read := 0
	for _, dir := range []string{w.path("runtime"), filepath.Join(w.stage, "sessions"), filepath.Join(w.stage, "serve.log")} {
		w.must(filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			read++
			data, err := os.ReadFile(path)
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("%s holds the secret", path)
			}
			return err
		}))
	}
	logs, _ := filepath.Glob(w.path("runtime/sessions/*/output.log"))
	found := slices.ContainsFunc(logs, func(path string) bool {
		data, _ := os.ReadFile(path)
		return bytes.Contains(data, []byte("[hidden]\n"))
	})
	if read < 20 || !found {
		t.Fatalf("%d files were read, and a log holds the hidden line: %v", read, found)
	}
}

func TestOnlyTheCommandOfAStepMayApplyOrRaiseAStory(t *testing.T) {
	t.Parallel()
	try := `"$SATELLE" story new "$STAGE/raise.toml" >> "$STAGE/$name" 2>&1 || true
"$SATELLE" apply >> "$STAGE/$name" 2>&1 || true
env -u SATELLE_ITEM -u SATELLE_GATE "$SATELLE" apply >> "$STAGE/$name" 2>&1 || true
`
	w := newWorld(t, "scripts/vet", "for file", try+"for file", "scripts/pr", "point pr-before", try)
	w.write(filepath.Join(w.stage, "raise.toml"), "title = \"another\"\ntext = \"a text\"\n")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("done", id)
	if said := w.read("vet"); said == "" || strings.Count(said, "is refused: this is the script of a gate, which only judges") != strings.Count(said, "\n") {
		t.Errorf("a gate did more than judge:\n%s", said)
	}
	if said := w.read("pr"); strings.Contains(said, "refused") || strings.Count(said, "is already applied") != 2 || !strings.Contains(said, "sto_") {
		t.Errorf("the command of a step was refused:\n%s", said)
	}
	w.stop()
}
