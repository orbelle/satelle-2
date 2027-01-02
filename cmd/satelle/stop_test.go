package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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

func (w *world) sessionNamed(id string) *world {
	session := *w
	session.env = append(w.onPath(), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID="+id)
	return &session
}

func (w *world) stops(id string, more ...string) (reason string) {
	w.t.Helper()
	groups := w.harness(w.factory).Hooks["Stop"]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		w.t.Fatalf("at a stop run %+v", groups)
	}
	out, fault, err := w.in(w.factory, append(slices.Clone(w.env), more...), "sh", "-c", `printf '{"session_id":"%s"}' "$1" | { `+groups[0].Hooks[0].Command+`; }`, "sh", id)
	if err != nil || fault != "" {
		w.t.Fatalf("the hook ends with %v\n%s", err, fault)
	}
	if out == "" {
		return ""
	}
	var said struct{ Decision, Reason string }
	w.must(json.Unmarshal([]byte(out), &said))
	if said.Decision != "block" || said.Reason == "" {
		w.t.Fatalf("the hook says %s", out)
	}
	return said.Reason
}

func (w *world) goes(id string) {
	w.t.Helper()
	if why := w.stops(id); why != "" {
		w.t.Fatalf("session %s is held back:\n%s", id, why)
	}
}

const freely = `gates = ["cancel-review"]`

func TestASessionReadsWhatItTookUntilItHasEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/delivery.toml", freely, "")
	session := w.sessionNamed("s-1")
	id, left := w.story("Part one", "a text"), w.story("Part two", "a text")
	const none, heading = "nothing moves 0: 2\n", "This session took, and it has not ended: 1\n- "
	if said := session.brief(w.factory); strings.Contains(said, "This session took") || !strings.Contains(said, none) {
		t.Errorf("before it took anything the brief is\n%s", said)
	}
	session.ok("move", id, "blocked", "it is stuck")
	w.contains(session.brief(w.factory), heading+id+" blocked: it waits for the orchestrator\n")
	if said := w.sessionNamed("s-2").brief(w.factory); strings.Contains(said, "This session took") {
		t.Errorf("another session reads\n%s", said)
	}
	w.ok("move", id, "@prior", "it goes on")
	w.contains(session.brief(w.factory), heading+id+" backlog: ")
	session.ok("story", "tag", left, "--add", "big")
	w.contains(session.brief(w.factory), "- "+left+" backlog: ")
	session.ok("leave", left)
	w.ok("move", id, "cancelled", "nobody needs it")
	if said := session.brief(w.factory); strings.Contains(said, "This session took") {
		t.Errorf("after one was left and one ended the brief is\n%s", said)
	}
}

func TestASessionIsHeldBackOnceForWhatIsNotDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("install", "hooks")
	blocked := func(title string, by *world) string {
		t.Helper()
		id := w.story(title, "a text")
		by.ok("move", id, "blocked", "it is stuck")
		return id
	}
	took, leads := w.sessionNamed("s-1"), w.sessionNamed("s-2")
	first := blocked("Part one", took)
	w.contains(took.stops("s-1"), "- "+first+" blocked: it waits for the orchestrator\n", "only the status of Satelle says that it did")
	took.goes("s-1")
	took.goes("s-1")
	second := blocked("Part two", took)
	w.contains(took.stops("s-1"), "- "+first+" blocked: ", "- "+second+" blocked: ")
	took.goes("s-1")

	leads.goes("s-2")
	other, third := blocked("Part three", w), blocked("Part four", w)
	leads.ok("move", other, "@prior", "it goes on")
	why := leads.stops("s-2")
	w.contains(why, "- "+third+" blocked: it waits for the orchestrator\n")
	if strings.Contains(why, first) || strings.Contains(why, second) {
		t.Errorf("it is held back for what another session took:\n%s", why)
	}
	leads.goes("s-2")
	took.goes("s-1")
	fourth := blocked("Part five", w)
	w.contains(leads.stops("s-2"), "- "+fourth+" blocked: ")
	leads.goes("s-2")
}

func TestWhatSatelleStartedIsNotHeldBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("install", "hooks")
	session, id := w.sessionNamed("s-1"), w.story("Part one", "a text")
	session.ok("move", id, "blocked", "it is stuck")
	for _, mark := range []string{"SATELLE_ITEM=" + id, "SATELLE_GATE=unit", "SATELLE_SESSION=s-1", "GROK_SESSION_ID=s-1"} {
		one := *session
		if strings.HasPrefix(mark, "GROK") {
			one.env = w.onPath()
		}
		if why := one.stops("s-1", mark); why != "" {
			t.Errorf("with %s it is held back:\n%s", mark, why)
		}
	}
	if session.stops("s-1") == "" {
		t.Error("the session itself is not held back, and the test shows nothing")
	}
}
