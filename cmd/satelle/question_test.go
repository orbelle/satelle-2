package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

const risky = "repository = \"child\"\ntags = [\"risk:high\"]"

var worded = []string{"workflows/factory.toml", "[gates.owner]\n", "[gates.owner]\nquestion = \"May {item} change {files}?\"\nyes = \"It goes on to the release.\"\nno = \"It goes back to the coder.\"\n"}

func TestAPersonAnswersTheQuestionOfAGateByEitherCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, worded...)
	one, two := w.story("Part one", part("one", "2", "2"), risky), w.story("Part two", part("two", "2", "2"), risky)
	w.serve()
	first := w.action(one)
	w.action(two)
	want := "May " + one + " change parts/one, tests/one.sh?"
	if first.Title != want || first.Mark != "the verdict of gate owner" || first.Unmarked {
		t.Errorf("status lists %+v", first)
	}
	number := fmt.Sprint(first.ID)
	w.contains(w.ok("status"), "\n    action "+number+", decide, only you: "+want+"\n", "\n    yes: It goes on to the release.\n    no: It goes back to the coder.\n    satelle reply "+number+" yes|no NOTE")
	if said := w.ok("reply", number, "yes", "it", "is", "safe"); said != "answered "+want+": yes" {
		t.Errorf("reply says %q", said)
	}
	w.ok("answer", two, "owner", "yes", "this", "too")
	w.at("done", one, two)
	w.logs(one, "started owner decide, only you: "+want, "it is safe")
	w.stop()
}

func TestTheQuestionOfAGateReachesTheOwnerWithARecommendation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, append([]string{"machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", orchestrated}, worded...)...)
	id := w.story("Part one", part("one", "2", "2"), risky)
	w.serve()
	open := w.action(id)
	number := fmt.Sprint(open.ID)
	w.contains(w.ok("status"), "action "+number+", decide, waits for the orchestrator: "+open.Title, "\n    satelle action pass "+number+" yes|no REASON")
	env := w.env
	w.env = append(slices.Clone(env), "CLAUDECODE=1")
	w.refused("gate owner is for the person owner to answer, and claude is not", "reply", number, "yes", "I know")
	w.refused("is passed on with a recommendation", "action", "pass", number, "It is safe.")
	w.ok("action", "pass", number, "yes", "It only adds a part.")
	w.env = env
	said := w.ok("status")
	w.contains(said, "action "+number+", decide, only you: "+open.Title, "\n    claude recommends yes: It only adds a part.\n", "\n    yes: It goes on to the release. (recommended)\n")
	if strings.Contains(said, "satelle action pass "+number) {
		t.Errorf("it can be passed on again:\n%s", said)
	}
	w.logs(id, "started owner decide, waits for the orchestrator: "+open.Title, "released "+number+" decide, only you, recommends yes", "It only adds a part.")
	w.ok("reply", number, "yes", "go on")
	w.at("done", id)
	w.stop()
}

func TestASessionAnswersAGateThatLetsTheOrchestratorAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, append([]string{"workflows/factory.toml", "person = \"owner\"\n", "person = \"owner\"\norchestrator = true\n"}, worded...)...)
	session := w.asSession()
	one, two := w.story("Part one", part("one", "2", "2"), risky), w.story("Part two", part("two", "2", "2"), risky)
	w.serve()
	numbers := map[string]string{}
	for _, id := range []string{one, two} {
		open := w.action(id)
		numbers[id] = fmt.Sprint(open.ID)
		w.contains(w.ok("status"), "action "+numbers[id]+", decide, waits for the orchestrator: "+open.Title)
	}
	session.refused("the orchestrator answers with its reason", "reply", numbers[one], "yes")
	session.refused("the orchestrator answers with its reason", "answer", two, "owner", "yes", "")
	session.ok("reply", numbers[one], "yes", "it", "only", "adds", "a", "part")
	session.ok("answer", two, "owner", "yes", "this", "adds", "one", "too")
	w.at("done", one, two)
	for id, reason := range map[string]string{one: "it only adds a part", two: "this adds one too"} {
		late := "action " + numbers[id] + " is closed: claude as orchestrator answered it first, with yes"
		w.refused(late, "reply", numbers[id], "no", "I looked")
		w.refused(late, "answer", id, "owner", "no", "I looked")
		for _, args := range [][]string{{"log", id}, {"story", "show", id}} {
			said := w.ok(args...)
			w.contains(said, reason)
			if !slices.ContainsFunc(strings.Split(said, "\n"), func(line string) bool {
				return strings.Contains(line, "claude as orchestrator") && strings.Contains(line, "owner") && strings.Contains(line, "passed")
			}) {
				t.Errorf("%v does not say that the orchestrator passed the gate:\n%s", args, said)
			}
		}
	}
	w.stop()
}

func TestAGateWithoutWordsShowsTheChangeByFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	story := w.story("Part one", part("one", "2", "2"), risky)
	article := w.story("On ledgers", "Say what a ledger is.\nmake attachments/article.txt A ledger only grows. | A ledger only grows, still.", `category = "article"`)
	w.serve()
	asked := map[string]host.Line{}
	w.until("the owner and the editor are asked", func() bool {
		for _, l := range w.status().Person {
			asked[l.Item] = l
		}
		return len(asked) == 2
	})
	for id, files := range map[string]map[string]string{story: {"parts/one": "\n+2\n", "tests/one.sh": "\n+grep -qx 2 parts/one\n"}, article: {"article.txt": "\n+A ledger only grows.\n"}} {
		change := asked[id].Change
		if change == nil || change.Cannot != "" {
			t.Fatalf("of %s status shows %+v", id, change)
		}
		for path, text := range files {
			i := slices.IndexFunc(change.Files, func(c host.Changed) bool { return strings.HasSuffix(c.Path, path) })
			if i < 0 || !strings.Contains(change.Files[i].Text, text) {
				t.Errorf("%s of %s is not shown with %q: %+v", path, id, text, change.Files)
			}
		}
	}
	w.contains(w.ok("status"), "\n    changes parts/one:\n", "\n    +2\n", "\n    changes tests/one.sh:\n", "article.txt:\n", "\n    +A ledger only grows.\n")
	w.stop()
}

func TestAYesStandsUntilTheFilesItWasAskedAboutChangeOtherwise(t *testing.T) {
	t.Parallel()
	w := newWorld(t, append([]string{"workflows/factory.toml", "person = \"owner\"\nwhen = { tag = \"risk:high\" }", "person = \"owner\"\ncarry_paths = true\nwhen = { paths = [\"tests/**\"] }",
		"workflows/delivery.toml", `"security", "owner"]`, `"security", "owner", "editor"]`}, worded...)...)
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	waitsForTheEditor := func(revision string) {
		t.Helper()
		w.until("the editor is asked about "+revision, func() bool {
			var now shown
			w.json(&now, "story", "show", id)
			return now.Revision == revision && slices.ContainsFunc(w.status().Person, func(l host.Line) bool { return l.Item == id && l.Gate == "editor" })
		})
	}
	commits := func(name, text string) string {
		out := w.ok("worktree", id, "/bin/sh", "-c", "printf '"+text+"' >> "+name+" && git add --all && git commit --quiet -m 'By hand' && git rev-parse HEAD")
		return strings.TrimSpace(out)
	}
	first := w.action(id)
	var now shown
	w.json(&now, "story", "show", id)
	asked := now.Revision
	w.ok("reply", fmt.Sprint(first.ID), "yes", "it is safe")
	waitsForTheEditor(asked)
	waitsForTheEditor(commits("notes", `a word\n`))
	if open := w.status().Actions; len(open) != 0 {
		t.Errorf("the owner is asked again: %+v", open)
	}
	w.contains(w.ok("story", "show", id), "it is safe; stands from answer ", "revision "+asked)
	w.logs(id, "stood owner", "for revision "+asked+" at ")

	commits("tests/one.sh", `true\n`)
	again := w.action(id)
	if again.ID == first.ID || again.Title != "May "+id+" change tests/one.sh?" {
		t.Errorf("it asks %+v", again)
	}
	w.contains(w.ok("status"), "last said yes to revision "+asked, "since then: changed otherwise: tests/one.sh", "\n    tests/one.sh:\n", "\n    ++true\n")
	w.ok("reply", fmt.Sprint(again.ID), "yes", "that is safe too")
	w.until("the editor is asked", func() bool {
		return slices.ContainsFunc(w.status().Person, func(l host.Line) bool { return l.Item == id && l.Gate == "editor" })
	})
	w.ok("answer", id, "editor", "yes", "well said")
	w.at("done", id)
	w.stop()
}

func TestAPersonGetsTheWorktreeOfAStoryAtRest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pause := filepath.Join(w.stage, "pause-after")
	w.write(pause, "")
	id, other := w.story("Part one", part("one", "1", "2")), w.story("Part two", part("two", "1", "2"))
	for _, held := range []string{id, other} {
		w.ok("hold", held, "by hand")
	}
	w.serve()
	revision := func() string {
		var now shown
		w.json(&now, "story", "show", id)
		return now.Revision
	}
	w.until("its revision is recorded", func() bool { return revision() != "" })
	dir, begun, open := w.path("runtime/work/"+id), filepath.Join(w.stage, "begun"), filepath.Join(w.stage, "open")
	gone := func(dir string) func() bool {
		return func() bool { _, err := os.Stat(dir); return errors.Is(err, os.ErrNotExist) }
	}
	if !gone(dir)() {
		t.Error("it has a worktree though nothing runs at it")
	}
	hand := w.command("worktree", id, "/bin/sh", "-c", "touch '"+begun+"'; while [ ! -e '"+open+"' ]; do sleep 0.1; done; echo by hand > notes && git add notes && git commit --quiet -m 'By hand'")
	w.must(hand.Start())
	t.Cleanup(func() { w.write(open, ""); hand.Wait() })
	w.until("the command works in the worktree", func() bool { return !gone(begun)() })
	w.refused("another satelle worktree "+id+" runs", "worktree", id, "true")
	w.ok("worktree", other, "true")
	w.until("the worktree of the other story goes", gone(w.path("runtime/work/"+other)))
	if gone(dir)() {
		t.Error("its worktree went while a person worked in it")
	}
	w.write(open, "")
	w.must(hand.Wait())
	made := w.git(w.child, "rev-parse", "satelle/"+id)
	if said := w.git(w.child, "log", "-1", "--format=%s", made); said != "By hand" {
		t.Errorf("the last commit of it is %q", said)
	}
	w.until("the ledger has the commit", func() bool { return revision() == made })
	w.until("its worktree goes", gone(dir))

	w.ok("unhold", id)
	w.until("its agent works", func() bool { return !gone(filepath.Join(dir, "parts/one"))() })
	w.refused("work on "+id+" runs", "worktree", id, "true")
	w.must(os.Remove(pause))
	w.at("done", id)
	w.refused(id+" has ended", "worktree", id, "true")
	w.stop()
}

func TestAPersonAnswersTheQuestionOfAStepByEitherCommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", "pass = \"plan\"\n", "pass = \"agree\"\n\n[steps.agree]\nperson = \"owner\"\nquestion = \"Shall {item} be built?\"\nyes = \"It is planned.\"\nno = \"It is set aside.\"\npass = \"plan\"\nfail = \"blocked\"\n")
	one, two := w.story("Part one", part("one", "2", "2")), w.story("Part two", part("two", "2", "2"))
	w.serve()
	first := w.action(one)
	w.action(two)
	want, number := "Shall "+one+" be built?", fmt.Sprint(first.ID)
	w.contains(w.ok("status"), "\n    action "+number+", decide, only you: "+want+"\n    step agree asks about revision ", "\n    yes: It is planned.\n    no: It is set aside.\n    satelle reply "+number+" yes|no NOTE")
	if said := w.ok("reply", number, "yes", "we", "need", "it"); said != "answered "+want+": yes" {
		t.Errorf("reply says %q", said)
	}
	w.ok("answer", two, "agree", "no", "nobody", "asked")
	w.at("done", one)
	w.at("blocked", two)
	w.logs(one, "decide, only you: "+want, "we need it")
	w.logs(two, "nobody asked")
	w.stop()
}
