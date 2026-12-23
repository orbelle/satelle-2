package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

func TestAStoryThatWaitedForItsTurnIsWorkedOnByTheWorkflowInForce(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.makeFactory()
	stage := t.TempDir()
	at := filepath.Join(i.factory, ".satelle")
	script := func(name, text string) {
		writeFile(t, filepath.Join(at, "scripts", name), "#!/bin/sh\nset -eu\n"+text+"\n")
		if err := os.Chmod(filepath.Join(at, "scripts", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	applies := func(what string) string {
		script("work", "echo "+what+" >> "+stage+"/done-by")
		git(t, i.factory, "add", "--all")
		git(t, i.factory, "commit", "-q", "-m", "Work by the "+what+" script")
		i.ok("apply")
		return i.status().Applied
	}
	writeFile(t, filepath.Join(at, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\nneeds = [\"turn\"]\ncommand = \"work\"\npass = \"last\"\n[steps.last]\nend = true\n"+
		"[gates.turn]\nask = \"turn-ask\"\nanswer = \"turn-answer\"\nevery = \"1s\"\n")
	script("turn-ask", "echo asked")
	script("turn-answer", "[ -e "+stage+"/turn ] || exit 75")
	first := applies("old")
	file := filepath.Join(i.home, "story.toml")
	writeFile(t, file, "title = \"A story\"\nrepository = \"trial\"\n")
	id := i.raise(file)
	i.serve()
	i.until("the story waits for its turn", func() bool {
		return slices.ContainsFunc(i.status().Waits, func(l host.Line) bool {
			return l.Item == id && strings.Contains(l.What, "gate turn waits for an answer from outside")
		})
	})
	second := applies("new")
	writeFile(t, filepath.Join(stage, "turn"), "")
	i.until("the story ends", func() bool { return strings.Contains(i.ok("story", "ls"), id+"  small  last") })
	if got := mustRead(t, filepath.Join(stage, "done-by")); got != "new\n" {
		t.Errorf("the work was done by %q", got)
	}
	if out := i.ok("story", "show", id); !strings.Contains(out, "from commit "+first+" to commit "+second) {
		t.Errorf("the story does not show the change from %s to %s:\n%s", first, second, out)
	}
}
