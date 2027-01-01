package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

const steering = `name = "steering"
start = "steer"

[steps.steer]
agent = "writer"
prime = true
KEY
pass = "over"

[steps.over]
end = true

[schedules.steer]
workflow = "steering"
every = "24h"
on = "factory"
repository = "child"
`

type steered struct {
	*world
	session             *world
	one, two, three     string
	marked, said, pause string
}

func newSteered(t *testing.T, key, does string) *steered {
	t.Helper()
	w := newWorld(t, "satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n\n[actions]\nfirst = \"orchestrator\"\n\n[machine]",
		"workflows/delivery.toml", "park = true", "park = true\nfor = \"orchestrator\"")
	w.write(w.path("workflows/steering.toml"), strings.Replace(steering, "KEY", key, 1))
	w.commit(w.factory, "Steer")
	w.ok("apply")
	s := &steered{world: w, session: w.asSession(), said: filepath.Join(w.stage, "steered"), pause: filepath.Join(w.stage, "waits")}
	for title, id := range map[string]*string{"One": &s.one, "Two": &s.two, "Three": &s.three} {
		*id = w.story(title, "a text")
		w.ok("move", *id, "blocked", "it", "is", "stuck")
	}
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	s.marked = strings.TrimSpace(w.ok("ask", s.three, file))
	w.ok("action", "pass", s.marked, "the", "account")
	w.write(s.pause, "")
	w.write(filepath.Join(w.stage, "does-steer"), fmt.Sprintf("one=%s two=%s three=%s marked=%s\ntries() { echo \"== $*\"; \"$SATELLE\" \"$@\" 2>&1 || true; }\n", s.one, s.two, s.three, s.marked)+does)
	return s
}

func (w *steered) tried(part string) string {
	w.t.Helper()
	path := w.said + "." + part
	w.until("the agent has tried "+part, func() bool { _, err := os.Stat(path); return err == nil })
	data, err := os.ReadFile(path)
	w.must(err)
	return string(data)
}

func says(t *testing.T, said, act, want string) {
	t.Helper()
	_, answer, found := strings.Cut(said, "== "+act)
	answer, _, _ = strings.Cut(answer, "\n== ")
	if _, answer, _ = strings.Cut(answer, "\n"); !found || !strings.Contains(answer, want) || want == "" && strings.Contains(answer, "refused") {
		t.Errorf("%s does not say %q:\n%s", act, want, said)
	}
}

func TestAnAgentOrchestratesWhileNoSessionIsThereAndLeavesTheRestToOneThatIs(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "orchestrates = true", `{
	tries begin
	tries hold "$one" it can wait
	tries reply "$marked" done
	tries request "a lamp"
	tries raise limit --mends money "The money is short"
} > "$STAGE/part"
mv "$STAGE/part" "$STAGE/steered.alone"
while test -e "$STAGE/waits"; do sleep 0.1; done
{
	tries hold "$two" it can wait
	tries unhold "$one"
} > "$STAGE/part"
mv "$STAGE/part" "$STAGE/steered.beside"
`)
	w.serve()
	task := strings.TrimSpace(w.ok("schedule", "start", "steer"))
	alone := w.tried("alone")
	for _, id := range []string{w.one, w.two} {
		says(t, alone, "begin", id)
	}
	says(t, alone, "hold", "is on hold until it is taken off: it can wait")
	says(t, alone, "reply", "is only for the operator")
	says(t, alone, "request", "request is refused: this is the agent of a step that acts as the orchestrator, and nobody who may ask speaks to it")
	w.contains(w.ok("log"), "raised limit for orchestrator: The money is short")

	w.session.refused("writer, the agent of "+task+", acts as the orchestrator and has begun on "+w.one, "unhold", w.one)
	w.must(os.Remove(w.pause))
	beside := w.tried("beside")
	says(t, beside, "hold", "and a session is there")
	says(t, beside, "unhold", "")
	w.until("the task has ended", func() bool { _, open := w.items()[task]; return !open || w.items()[task].Step == "over" })

	w.session.ok("begin", w.two)
	w.contains(w.session.ok("begin"), "begun by claude at ")
	w.session.ok("leave", w.two)
	w.session.ok("hold", w.one, "--until", "2090-01-01T10:00", "not", "now")
	byAgent := "writer as orchestrator for " + task
	log := w.ok("log", w.one)
	var held []string
	for line := range strings.Lines(log) {
		if strings.Contains(line, "not now") || strings.Contains(line, "it can wait") {
			held = append(held, line)
		}
	}
	if len(held) != 2 || !strings.Contains(held[0], byAgent) || strings.Contains(held[1], byAgent) || !strings.Contains(held[1], "claude") {
		t.Errorf("the log does not tell the agent from the session:\n%s", log)
	}

	again := strings.TrimSpace(w.ok("schedule", "start", "steer"))
	w.until("the next task has nothing to do", func() bool {
		rows := w.status().Schedules
		return len(rows) == 1 && rows[0].Last != nil && rows[0].Last.Item == again && rows[0].Last.Nothing()
	})
	if n := w.prompts("- step: steer"); n != 1 {
		t.Errorf("%d agents were started", n)
	}
	w.stop()
}

func TestAnAgentWithoutTheKeyOnlyRaises(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "", `{
	tries hold "$one" it can wait
	tries begin "$one"
	tries raise limit --mends money "The money is short"
} > "$STAGE/part"
mv "$STAGE/part" "$STAGE/steered.alone"
`)
	w.serve()
	w.ok("schedule", "start", "steer")
	alone := w.tried("alone")
	says(t, alone, "hold", "hold is refused: this is an agent's session, which reports only through its own verdict")
	says(t, alone, "begin", "begin is refused: this is an agent's session")
	w.contains(w.ok("log"), "raised limit for orchestrator: The money is short")
	w.stop()
}

func TestTheAgentOfAStepAnswersAGateAsTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, append([]string{"satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n\n[machine]",
		"workflows/factory.toml", "person = \"owner\"\n", "person = \"owner\"\norchestrator = true\n"}, worded...)...)
	w.write(w.path("workflows/steering.toml"), strings.Replace(steering, "KEY", "orchestrates = true", 1))
	w.commit(w.factory, "Steer")
	w.ok("apply")
	one, two := w.story("Part one", part("one", "2", "2"), risky), w.story("Part two", part("two", "2", "2"), risky)
	w.serve()
	number := w.action(one).ID
	w.action(two)
	w.write(filepath.Join(w.stage, "does-steer"), fmt.Sprintf("\"$SATELLE\" reply %d yes it only adds a part\n\"$SATELLE\" answer %s owner yes this adds one too\n", number, two))
	task := strings.TrimSpace(w.ok("schedule", "start", "steer"))
	w.at("done", one, two)
	for id, reason := range map[string]string{one: "it only adds a part", two: "this adds one too"} {
		for _, args := range [][]string{{"log", id}, {"story", "show", id}} {
			w.contains(w.ok(args...), "writer as orchestrator for "+task, reason)
		}
	}
	w.stop()
}

func TestASatelleThatServesStartsARunForWhatWaitsAndSaysWhy(t *testing.T) {
	t.Parallel()
	w := newSteered(t, "orchestrates = true", "")
	w.edit("workflows/steering.toml", "on = \"factory\"", "on = \"factory\"\nwhen_waiting = true")
	w.commit(w.factory, "Steer at once")
	w.ok("apply")
	w.ok("schedule", "hold", "steer", "wait")
	w.serve()
	w.lackIsListed()
	ended := func(id string) func() bool {
		return func() bool { last := w.status().Schedules[0].Last; return last != nil && last.Item == id }
	}
	first := strings.TrimSpace(w.ok("schedule", "start", "steer"))
	w.until("the run by hand has ended", ended(first))
	w.ok("schedule", "unhold", "steer")
	four := w.story("Four", "a text")
	w.ok("move", four, "blocked", "it", "is", "stuck")

	runs := func() []entry {
		return slices.DeleteFunc(w.entries("", "created"), func(e entry) bool { return !strings.HasPrefix(e.Item, "tsk_") })
	}
	w.until("a run begins by itself", func() bool { return len(runs()) > 1 })
	second := runs()[1]
	moved := w.entries(four, "moved")
	stuck, err := time.Parse(time.RFC3339Nano, moved[len(moved)-1].At)
	w.must(err)
	began, err := time.Parse(time.RFC3339Nano, second.At)
	w.must(err)
	if took := began.Sub(stuck); took < 0 || took > 5*time.Second {
		t.Errorf("the run began %s after the story was stuck", took)
	}
	w.until("that run has ended", ended(second.Item))
	w.contains(w.ok("log", second.Item), four+" waits for the orchestrator")
	w.contains(w.ok("status"), second.Item+" passed, because "+four+" waited")
	if last := w.status().Schedules[0].Last; !slices.Equal(last.Because, []string{four}) {
		t.Errorf("the status says that the run began because of %q", last.Because)
	}
	if n := len(runs()); n != 2 {
		t.Errorf("there are %d runs", n)
	}
	w.stop()
}
