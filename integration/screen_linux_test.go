package integration

import (
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

var sequence = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\]8;;.*?\x1b\\|\r`)

func lastFrame(said string) string {
	frames := strings.Split(said, "\x1b[H")
	if len(frames) < 3 {
		return ""
	}
	return sequence.ReplaceAllString(frames[len(frames)-2], "")
}

func TestAPersonFollowsAStoryOnTheScreenOfTheTerminalToItsEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.serve()
	goOn := w.pauses("first")

	cmd := fixtureCommand(t, "script", "--quiet", "--return", "--flush", "--command", "stty rows 24 cols 80; exec satelle", "/dev/null")
	cmd.Env, cmd.Dir = m.env, m.factory
	keys, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	screen := testutil.Start(t, cmd)
	shows := func(what, want string) {
		t.Helper()
		w.await("the screen shows "+what, func() bool {
			if screen.Ended() {
				t.Fatalf("the screen ended:\n%s", screen.Said())
			}
			return regexp.MustCompile(want).MatchString(lastFrame(screen.Said()))
		})
	}
	shows("a factory that is served and does nothing", `^trial  serves  (?s:.*)\nRunning 0\n`)
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")
	shows("the story at its first step", `\nRunning 1\n  `+id+`  first  `)
	goOn()
	shows("that nothing runs and that the story is at its end", `\nRunning 0\n(?s:.*)\nLatest\n(?s:.*)`+id+`  .*now at last`)
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	w.await("the screen ends", screen.Ended)
	w.endsWell(screen)
}
