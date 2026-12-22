package main

import (
	"encoding/json"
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
			w := newWorld(t)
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
