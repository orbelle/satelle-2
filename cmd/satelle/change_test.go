package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
)

func TestTheWorkflowChangesWhileOneStoryIsStoppedAndAnotherRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	running := w.story("Part running", part("running", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
	stopped := w.story("Part stopped", part("stopped", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
	w.serve()
	w.until("the owner is asked about both", func() bool { return len(w.status().Person) == 2 })
	w.ok("move", stopped, "blocked", "the", "process", "is", "at", "fault")

	flow, err := os.ReadFile(w.path("workflows/delivery.toml"))
	w.must(err)
	text := strings.Replace(string(flow), "[steps.approval]\ngates = [\"review\",", "[steps.approval]\ngates = [\"lint\", \"review\",", 1)
	w.write(w.stage+"/delivery.toml", text)
	gates, err := os.ReadFile(w.path("workflows/factory.toml"))
	w.must(err)
	w.write(w.stage+"/factory.toml", "[gates.lint]\ncommand = \"lint\"\n\n"+string(gates))
	w.write(w.stage+"/lint", "#!/bin/sh\necho linted by the new script\n")
	w.must(os.Chmod(w.stage+"/lint", 0o755))
	w.write(w.stage+"/pr", "#!/bin/sh\necho the new pr script; exit 1\n")
	fix := w.story("Lint before approval", "copy .satelle/workflows/delivery.toml delivery.toml\ncopy .satelle/workflows/factory.toml factory.toml\n"+
		"copy .satelle/scripts/lint lint\ncopy .satelle/scripts/pr pr", `repository = "factory"`, `category = "substrate"`)
	w.at("done", fix)
	if n := len(w.entries("", "applied")); n != 2 {
		t.Fatalf("applied %d times", n)
	}

	w.ok("move", stopped, "@prior", "the process is mended")
	w.until("the owner is asked about both again", func() bool { return len(w.status().Person) == 2 })
	if out := w.ok("log", stopped); !strings.Contains(out, "linted by the new script") {
		t.Fatalf("the resumed story is not on the new workflow:\n%s", out)
	}
	w.ok("answer", running, "owner", "no", "once more, please")
	w.until("the running story comes back", func() bool {
		return len(w.status().Person) == 2 && slices.Equal(tail(w.moves(running), 4), []string{"code", "unit-tests", "pr", "approval"})
	})
	if out := w.ok("log", running); strings.Contains(out, "lint") || strings.Contains(out, "the new pr script") {
		t.Fatalf("the running story left its own version:\n%s", out)
	}
	w.ok("answer", running, "owner", "yes", "fine")
	w.ok("answer", stopped, "owner", "yes", "fine")
	w.at("done", running, stopped)
	w.stop()
}

func TestAnAgentIsTakenOutOnlyWhenNoOtherStoryNeedsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "scripts/validate", "test -s", "\"$SATELLE\" check || exit 1\ntest -s")
	other := w.story("Part one", part("one", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
	w.serve()
	w.until("the owner is asked", func() bool { return len(w.status().Person) == 1 })
	main := w.git(w.factory, "rev-parse", "main")

	var orders []string
	for _, name := range []string{"agents.toml", "workflows/article.toml", "workflows/delivery.toml", "workflows/factory.toml", "workflows/substrate.toml"} {
		data, err := os.ReadFile(w.path(name))
		w.must(err)
		file := strings.ReplaceAll(name, "/", "-")
		w.write(w.stage+"/"+file, strings.NewReplacer(`agent = "coder"`, `agent = "builder"`, `"reviewer"`, `"judge"`,
			"[agents.coder]", "[agents.builder]", "[agents.reviewer]", "[agents.judge]").Replace(string(data)))
		orders = append(orders, "copy .satelle/"+name+" "+file)
	}
	change := w.story("Take two agents out", strings.Join(orders, "\n"), `repository = "factory"`, `category = "substrate"`)
	refusal := other + " has not ended and still uses agent coder, which agents.toml no longer holds"
	w.until("check refuses the change", func() bool { return strings.Contains(w.ok("log", change), refusal) })
	if now := w.git(w.factory, "rev-parse", "main"); now != main {
		t.Errorf("AC5: the change is merged at %s", now)
	}
	if n := len(w.entries("", "applied")); n != 1 {
		t.Errorf("AC5: applied %d times", n)
	}
	if moves := w.moves(change); slices.Contains(moves, "apply") {
		t.Errorf("AC5: the change went on: %v", moves)
	}

	w.ok("answer", other, "owner", "yes", "fine")
	w.at("done", other, change)
	if n := len(w.entries("", "applied")); n != 2 {
		t.Errorf("AC5: applied %d times", n)
	}
	if out := w.git(w.factory, "show", "main:.satelle/agents.toml"); strings.Contains(out, "[agents.coder]") || strings.Contains(out, "[agents.reviewer]") {
		t.Errorf("AC5: the agents are still there:\n%s", out)
	}
	w.stop()
}

func tail(list []string, n int) []string { return list[max(0, len(list)-n):] }

func TestResumingAtAStepThatIsGoneNeedsTheStepToUse(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	w.ok("move", id, "blocked", "wait")
	w.edit("workflows/delivery.toml", `start = "backlog"`, `start = "intake"`)
	w.edit("workflows/delivery.toml", "[steps.backlog]", "[steps.intake]")
	w.commit(w.factory, "Rename the first step")
	w.ok("apply")
	w.refused("backlog", "move", id, "@prior")
	w.ok("move", id, "@prior", "--at", "intake", "it has a new name")
	if got := w.items()[id].Step; got != "intake" {
		t.Fatalf("the story is at %s", got)
	}
}

func TestAStoryWhoseWorkflowHasNoStopIsMovedToTheAppliedWorkflow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("On ledgers", "Say what a ledger is.", `category = "article"`)
	w.refused("already on the applied workflow", "move", id, "draft", "--adopt")
	w.edit("workflows/article.toml", `start = "draft"`, `start = "sketch"`)
	w.edit("workflows/article.toml", "[steps.draft]", "[steps.sketch]")
	w.edit("workflows/article.toml", "fail = \"draft\"\n\n[steps.sign-off]", "fail = \"sketch\"\n\n[steps.sign-off]")
	w.edit("workflows/article.toml", `fail = "draft"`, `fail = "sketch"`)
	w.commit(w.factory, "Rename the first step")
	w.ok("apply")
	w.ok("move", id, "sketch", "--adopt", "the first step has a new name")
	if got := w.items()[id].Step; got != "sketch" {
		t.Fatalf("the story is at %s", got)
	}
}

func TestAStoryWhoseRolesNobodyHoldsIsTakenOnOrEndedFromAShell(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	u, err := user.Current()
	w.must(err)
	settings := func(role string) string {
		return fmt.Sprintf("name = \"small\"\n[machine]\n[roles]\n%s = [\"see\", \"change\", \"answer\", \"manage\"]\n[people]\n%q = [%q]\n", role, u.Username, role)
	}
	const parked = "[steps.dropped]\nend = true\n[steps.process]\npark = true\n[[route]]\nfrom = [\"first\"]\nto = \"process\"\n" +
		"[[route]]\nfrom = [\"process\"]\nto = \"first\"\nby = [\"admin\"]\n[[route]]\nfrom = [\"process\"]\nto = \"dropped\"\nby = [\"admin\"]\n"
	f := w.small("small", oneCommand+parked, "satelle.toml", settings("admin"))
	f.ok("apply")
	first := f.status().Applied
	taken, ended := f.story("One", "a text", ""), f.story("Two", "a text", "")
	for _, id := range []string{taken, ended} {
		f.ok("move", id, "process", "the process is at fault")
	}
	f.write(f.path("workflows/small.toml"), oneCommand)
	f.write(f.path("satelle.toml"), settings("lead"))
	f.commit(f.factory, "Take the step and the role out")
	applied := f.ok("apply")
	for _, id := range []string{taken, ended} {
		note := "note: " + id + " is stuck at process, which waits for admin: no route from process is open to anybody, so a person with the right answer can use " +
			"satelle move " + id + " dropped REASON, or satelle move " + id + " STEP --adopt REASON, where STEP is first\n"
		if strings.Count(applied, note) != 1 || strings.Count(applied, id+" is stuck") != 1 {
			t.Errorf("the apply does not name %s once:\n%s", id, applied)
		}
	}
	second := f.status().Applied

	f.refused("is for admin, and "+u.Username+" is not one", "move", taken, "first", "go on")
	f.refused("satelle move "+taken+" dropped REASON, or satelle move "+taken+" STEP --adopt REASON, where STEP is first", "move", taken, "first", "go on")
	f.ok("move", taken, "first", "--adopt", "the process is mended")
	f.ok("move", ended, "dropped", "nobody wants it")
	for id, want := range map[string][]string{
		taken: {u.Username + " as lead", "the process is mended; no route from process was open to anybody", "from commit " + first + " to commit " + second},
		ended: {u.Username + " as lead", "nobody wants it; no route from process was open to anybody"},
	} {
		out := f.ok("log", id)
		for _, text := range want {
			if !strings.Contains(out, text) {
				t.Errorf("the log of %s does not hold %q:\n%s", id, text, out)
			}
		}
	}
	if items := f.items(); items[taken].Step != "first" || !items[ended].Ended {
		t.Errorf("they are %+v", items)
	}
}

func TestAStoryThatWaitedForItsTurnIsWorkedOnByTheWorkflowInForce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := w.small("small", strings.Replace(oneCommand, "command =", "needs = [\"turn\"]\ncommand =", 1)+
		"[gates.turn]\nask = \"send\"\nanswer = \"reply\"\nevery = \"1s\"\n")
	applies := func(what string) string {
		t.Helper()
		f.script(f.path("scripts/small"), "echo "+what+" >> \"$STAGE/done-by\"")
		f.commit(f.factory, "Work by the "+what+" script")
		f.ok("apply")
		return f.status().Applied
	}
	first := applies("old")
	id := f.story("A story", "a text", "")
	f.serve()
	t.Cleanup(func() {
		if f.serving != nil {
			f.kill()
		}
	})
	f.until("the story waits for its turn", func() bool {
		return slices.ContainsFunc(f.status().Waits, func(l factory.Line) bool {
			return l.Item == id && strings.Contains(l.What, "gate turn waits for an answer from outside")
		})
	})
	second := applies("new")
	f.write(filepath.Join(f.stage, "answer"), "")
	f.end(id)
	if got := f.read("done-by"); got != "new\n" {
		t.Errorf("the work was done by %q", got)
	}
	if out := f.ok("story", "show", id); !strings.Contains(out, "from commit "+first+" to commit "+second) {
		t.Errorf("the story does not show the change from %s to %s:\n%s", first, second, out)
	}
	f.stop()
}
