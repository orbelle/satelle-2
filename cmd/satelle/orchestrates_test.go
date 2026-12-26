package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const sessionHeard = "runtime/session-heard.json"

func newAttended(t *testing.T) (w, session *world) {
	t.Helper()
	w = newWorld(t, "satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\n\n[machine]")
	return w, w.asSession()
}

func (w *world) asSession() *world {
	session := *w
	session.env = append(slices.Clone(w.env), "CLAUDECODE=1")
	return &session
}

func (w *world) lastHeard(ago time.Duration) time.Time {
	w.t.Helper()
	at := time.Now().Add(-ago).UTC()
	data, err := json.Marshal(at)
	w.must(err)
	w.must(os.WriteFile(w.path(sessionHeard+".test"), data, 0o600))
	w.must(os.Rename(w.path(sessionHeard+".test"), w.path(sessionHeard)))
	return at
}

func (w *world) attended(when string, want bool) {
	w.t.Helper()
	if s := w.status().Session; s == nil || s.There != want {
		w.t.Fatalf("%s the status says of the session %+v", when, s)
	}
}

func TestASessionIsThereWhileItsCommandRunsAndForATimeAfterIt(t *testing.T) {
	t.Parallel()
	w, session := newAttended(t)
	w.attended("before any session", false)
	first := session.query(question(`"stories":{}`))
	waits := session.follows("--wait", "1h", since(first, `"stories":{}`))
	there := func() bool { return w.status().Session.There }
	w.attended("after the first command", true)
	w.lastHeard(2 * time.Hour)
	w.until("the session is heard again while its command runs", there)
	w.must(waits.cmd.Process.Signal(syscall.SIGTERM))
	waits.ends()
	waits.cmd.Wait()
	w.attended("after the command ended", true)
	w.lastHeard(2 * time.Hour)
	w.attended("once its time is over", false)
}

func TestASessionThatDoesNotComeBackAfterARestartIsGoneWhenItsTimeIsOver(t *testing.T) {
	t.Parallel()
	w, session := newAttended(t)
	serves := func() {
		w.serve()
		w.until("serve runs", func() bool { return w.status().Serving })
	}
	serves()
	session.ok("story", "ls")
	w.kill()
	serves()
	w.attended("after a restart within its time", true)
	w.kill()
	at := w.lastHeard(2 * time.Hour)
	serves()
	w.attended("after a restart past its time", false)
	w.at("done", w.story("Part one", part("one", "2", "2")))
	if s := w.status().Session; s.There || s.Heard == nil || !s.Heard.Equal(at) {
		t.Errorf("of a session last heard at %s the status says %+v", at, s)
	}
	w.stop()
}

func TestAServeThatASessionStartedIsNoSessionWhenItGoesOnAsANewProgram(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t, "satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\n\n[machine]")
	env := w.env
	w.env = w.asSession().env
	w.serve()
	w.env = env
	w.until("the start of serve is heard", func() bool { return w.status().Session.There })
	w.until("serve runs", func() bool { return w.status().Serving })
	at := w.lastHeard(2 * time.Hour)
	w.ok("update")
	w.runsAs(newer)
	if s := w.status().Session; s.There || !s.Heard.Equal(at) {
		t.Errorf("of a session last heard at %s the status says %+v", at, s)
	}
	w.stop()
}

func TestAFactoryWithoutTheTimeKeepsAndSaysNothingOfASession(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	session := w.asSession()
	session.ok("story", "ls")
	if s := session.status().Session; s != nil {
		t.Errorf("the status says of a session %+v", s)
	}
	for said := range strings.Lines(session.ok("status")) {
		if strings.HasPrefix(said, "orchestrator:") {
			t.Errorf("the status says %q", said)
		}
	}
	if _, err := os.Stat(w.path(sessionHeard)); !os.IsNotExist(err) {
		t.Errorf("when a session was heard is kept: %v", err)
	}
}

func TestACommandGoesOnWhenItCannotBeKeptThatItsSessionIsThere(t *testing.T) {
	t.Parallel()
	w, session := newAttended(t)
	id := w.story("Part one", "a text")
	w.must(os.Mkdir(w.path("runtime/session-heard.lock"), 0o700))
	if out := session.ok("story", "ls"); !strings.Contains(out, id) || !strings.Contains(out, "satelle: that this session is there cannot be written: ") {
		t.Errorf("the command says:\n%s", out)
	}
}
