package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const takesRequests = "[requests]\nworkflow = \"article\"\n\n[depends]"

func (w *world) ownsPress() {
	w.t.Helper()
	w.write(w.path("owns.toml"), "longest_exception = \"4h\"\n"+pressOwns)
	w.commit(w.factory, "Who owns what")
	w.ok("apply")
}

func TestAnOpenedSessionWorksUnderAnExceptionFromItsBeginToItsEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", takesRequests)
	w.ownsPress()
	line := w.hooked("claude")
	const token = "tok-made-up-4711"
	const owned = "cd x && press print --token " + token
	w.denies(line, w.factory, owned)
	w.asSession().refused("only a person opens an exception", "exception", "begin", "child", "--for", "1h", "the press is down")
	w.refused("needs a time", "exception", "begin", "child", "the press is down")
	w.denies(line, w.factory, owned)

	said := w.ok("exception", "begin", "child", "--for", "1h", "the press is down")
	id, request := regexp.MustCompile(`exc_[0-9a-z]+`).FindString(said), regexp.MustCompile(`sto_[0-9a-z]+`).FindString(said)
	if id == "" || request == "" {
		t.Fatalf("it does not name the exception and its request:\n%s", said)
	}
	w.passes(line, w.factory, owned)
	open := w.status().Exceptions
	if len(open) != 1 || open[0].ID != id || len(open[0].Ran) != 1 {
		t.Fatalf("status holds %+v", open)
	}
	ran := 1
	for program := range installedAt {
		if program == "claude" {
			continue
		}
		t.Run(program, func(t *testing.T) {
			on := *w
			on.t = t
			on.passes(on.hooked(program), w.factory, owned)
			ran++
			if now := w.status().Exceptions; len(now) != 1 || len(now[0].Ran) != ran {
				t.Errorf("after %d commands status holds %+v", ran, now)
			}
		})
	}
	shown := fmt.Sprintf("exception %s is open for repository child until %s: the press is down", id, open[0].Until.Local().Format("2006-01-02 15:04:05"))
	w.contains(w.ok("status"), shown)
	w.contains(w.asSession().brief(w.factory), shown)

	w.refused("what was changed", "exception", "end", " ")
	w.contains(w.ok("exception", "end", "new plates"), "ended "+id)
	w.denies(line, w.factory, owned)
	if left := w.status().Exceptions; len(left) != 0 || strings.Contains(w.brief(w.factory), id) {
		t.Errorf("after its end it is still shown: %+v", left)
	}
	log := w.ok("log", request)
	w.contains(log, "the press is down", "new plates", "press")
	w.contains(w.ok("story", "show", request), "Ran under it: press", "new plates")
	for did, want := range map[string]int{"exception.begun": 1, "exception.ran": ran, "exception.ended": 1} {
		if n := len(w.entries(request, did)); n != want {
			t.Errorf("the log holds %s %d times:\n%s", did, n, log)
		}
	}
	if strings.Contains(log+w.ok("log", request, "--json"), token) {
		t.Error("the log holds an argument of the command")
	}
}
