package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeStoppedWhileGitReadsWhatTheWorkLeftFailsNoWork(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind, ended, step string
		article           bool
		lapsed            int
	}{
		{"an agent", "claude", "code", false, 1},
		{"a command of a step", "pr", "pr", false, 1},
		{"a command of a gate", "story-shapestory-shape", "backlog", false, 1},
		{"a cold review", "grok", "plan", false, 1},
		{"a question to the outside", "legal-asklegal", "sign-off", true, 1},
		{"an outside check", "legal-answerlegal", "sign-off", true, 0},
	} {
		t.Run(c.kind, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "scripts/legal-ask", "echo ", "touch attachments/article.txt\necho ",
				"scripts/legal-answer", "test -e ", "touch attachments/article.txt\ntest -e ")
			w.git(w.child, "branch", "-m", "main", "trunk")
			w.git(w.child, "symbolic-ref", "refs/heads/main", "refs/heads/trunk")
			w.wrapGit(`case "$*" in
*" rev-parse HEAD refs/heads/main "* | *" write-tree")
	if grep -q "^end [^ ]* $(cat "$STAGE/hold") " "$STAGE/notes" && mv "$STAGE/hold" "$STAGE/held"; then
		exec sleep 300
	fi 2> /dev/null ;;
esac
exec "$real" "$@"
`)
			w.write(filepath.Join(w.stage, "hold"), c.ended)
			w.write(filepath.Join(w.stage, "legal-answer"), "yes\n")
			text, key := part("one", "2", "2"), `repository = "child"`
			if c.article {
				text, key = "make attachments/article.txt A ledger only grows. | It grows.", `category = "article"`
			}
			id := w.story("Part one", text, key)
			w.serve()
			if c.article {
				w.until("the editor is asked", func() bool { return len(w.status().Person) == 1 })
				w.ok("answer", id, "editor", "yes", "it reads well")
			}
			w.until("git reads what the work left", func() bool { return w.read("held") != "" })
			w.stop()
			if n := len(w.entries(id, "lapsed")); n != c.lapsed {
				t.Errorf("%d attempts were given back and not %d", n, c.lapsed)
			}
			if s := w.status(); len(s.Runs) != 0 {
				t.Errorf("something still runs: %+v", s.Runs)
			}
			if step := w.items()[id].Step; step != c.step {
				t.Errorf("the item is at %s and not at %s", step, c.step)
			}
			w.git(w.child, "symbolic-ref", "--delete", "refs/heads/main")
			w.git(w.child, "branch", "-m", "trunk", "main")
			w.serve()
			w.at("done", id)
			w.stop()
			var last, given string
			for _, e := range w.entries(id, "") {
				switch e.Did {
				case "lapsed":
					given = last
				case "started":
					var started struct{ Gate string }
					w.must(json.Unmarshal(e.Evidence, &started))
					last = e.Step + "/" + started.Gate
					if given != "" && last != given {
						t.Errorf("%s was given back, and %s was started next", given, last)
					}
					given = ""
				}
			}
			if given != "" {
				t.Errorf("%s was not started again", given)
			}
			for _, e := range w.entries(id, "finished") {
				if !strings.Contains(string(e.Evidence), `"passed"`) {
					t.Errorf("a stop was recorded as a result at %s: %s", e.Step, e.Evidence)
				}
			}
		})
	}
}

func TestWorkThatAStoppedServeCommittedAndWhatFollowsItReachTheLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pause := filepath.Join(w.stage, "pause-after")
	w.write(pause, "")
	id := w.story("Part one", part("one", "1", "2"))
	work := w.path("runtime/work/" + id)
	w.serve()
	w.until("the agent has changed the files", func() bool {
		_, one := os.Stat(filepath.Join(work, "parts/one"))
		_, two := os.Stat(filepath.Join(work, "tests/one.sh"))
		return one == nil && two == nil
	})
	w.stop()
	branch := "refs/heads/satelle/" + id
	kept := w.git(w.child, "rev-parse", branch)
	if got := w.git(w.child, "show", kept+":parts/one"); got != "1" {
		t.Fatalf("the stopped step left %q", got)
	}
	w.must(os.Remove(pause))
	w.serve()
	w.at("done", id)
	w.stop()

	var last string
	revised, entered := false, 0
	for _, e := range w.entries(id, "") {
		var said struct {
			ID, To, Gate, Verdict string
			After                 struct{ ID string }
			Revision              json.RawMessage
		}
		w.must(json.Unmarshal(e.Evidence, &said))
		switch {
		case e.Did == "revised":
			revised = revised || said.ID == kept
		case e.Did == "moved" && said.To == "code":
			entered++
		case e.Did == "finished" && said.Verdict != "passed":
			t.Errorf("a result at %s is not passed: %s", e.Step, e.Evidence)
		case e.Did == "finished" && e.Step == "code" && said.Gate == "":
			last = said.After.ID
		case e.Did == "started" && (said.Gate == "scope" || said.Gate == "vet" || said.Gate == "unit"):
			var on struct{ ID string }
			w.must(json.Unmarshal(said.Revision, &on))
			if last == "" || on.ID != last {
				t.Errorf("gate %s judges %s, and the last commit is %q", said.Gate, on.ID, last)
			}
		}
	}
	if !revised || entered != 1 || last == "" || last == kept {
		t.Fatalf("the ledger names %s: %v, code was entered %d times, and its work ended at %q", kept, revised, entered, last)
	}
	w.git(w.child, "merge-base", "--is-ancestor", kept, last)
	if got := w.git(w.child, "show", last+":parts/one"); got != "2" {
		t.Errorf("the last commit holds %q", got)
	}
	if got := w.git(w.child, "for-each-ref", "refs/satelle/left/"); got != "" {
		t.Errorf("commits were left by a reset: %s", got)
	}
}
