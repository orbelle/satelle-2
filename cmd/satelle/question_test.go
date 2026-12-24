package main

import (
	"fmt"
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
	w := newWorld(t, append([]string{"satelle.toml", "items = 4", orchestrated}, worded...)...)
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
