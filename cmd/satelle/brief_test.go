package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func (w *world) in(dir string, env []string, name string, args ...string) (out, fault string, err error) {
	w.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	var said, failed strings.Builder
	cmd.Stdout, cmd.Stderr = &said, &failed
	err = cmd.Run()
	return said.String(), failed.String(), err
}

func (w *world) brief(dir string) string {
	w.t.Helper()
	out, fault, err := w.in(dir, w.env, w.program, "brief")
	if err != nil || fault != "" {
		w.t.Fatalf("brief in %s: %v\n%s", dir, err, fault)
	}
	return out
}

func TestASessionIsToldWhatWaitsAndAsksTheOperatorAsTheBriefSays(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", orchestrated)
	asks := w.story("Part asked", part("asked", "2", "2")+"\n"+asking)
	w.serve()
	w.action(asks)
	w.stop()
	other := w.story("Part other", part("other", "2", "2"), `repository = "child"`, `source = "shop"`)
	told := w.ok("message", "tell", asks, "Take the\nred one")
	w.ok("message", "receive", other, "--way", "mail", "--id", "m-1", "--from", "eve@shop.example", "Is it done?")
	w.env = append(slices.Clone(w.env), "CLAUDECODE=1")

	said := w.brief(w.factory)
	w.contains(said, "Satelle factory trial, in "+w.factory, "satelle ask ITEM FILE", "stands under Actions",
		`kind = "do"`, "done, cannot, back", `kind = "decide"`, "none, back", `kind = "allow"`, "once, always, no, back")
	w.inOrder(said, "Waits for the orchestrator: 1\n", "- "+asks+" plan: Part asked: action ", "decide: Which part\n",
		"Messages to the orchestrator without an answer", ": 1\n", "- "+told+" about "+asks+" from ", ": Take the red one\n",
		"from outside without an answer", ": 1\n", "- "+other+": Part other: 1 new, the last from eve@shop.example by mail\n")
	linked := filepath.Join(filepath.Dir(w.factory), "linked")
	w.git(w.factory, "worktree", "add", "--quiet", linked)
	for _, dir := range []string{w.path("scripts"), linked} {
		if there := w.brief(dir); there != said {
			t.Errorf("in %s the brief is\n%s", dir, there)
		}
	}

	file := filepath.Join(w.stage, "question.toml")
	w.write(file, "kind = \"decide\"\ntitle = \"May it go out\"\nreason = \"it cannot be called back\"\n[[options]]\ntitle = \"today\"\nfollows = \"all have it\"\nrecommended = true\n[[options]]\ntitle = \"later\"\nfollows = \"nobody has it\"\n")
	w.ok("ask", other, file)
	if open := w.action(other); open.Title != "May it go out" {
		t.Errorf("under Actions stands %+v", open)
	}
	w.ok("message", "answer", told, "It is taken")
	w.ok("message", "write", other, "Not yet")
	if said = w.brief(w.factory); strings.Contains(said, "Take the red one") || strings.Contains(said, "from outside") {
		t.Errorf("what was answered is still in the brief:\n%s", said)
	}
}

func TestTheBriefIsSilentOutsideOfAFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if said := w.brief(w.child); said != "" {
		t.Errorf("outside of a factory it says\n%s", said)
	}
}

func TestABriefThatIsTooLongCountsTheRestAndNamesTheCommand(t *testing.T) {
	t.Parallel()
	words := strings.Repeat("é", 4000)
	status := func(waits, messages int) (s host.Status) {
		s.Name = "trial"
		v := engine.View{Kind: engine.InStopped}
		for i := range waits {
			v.Entries = append(v.Entries, engine.Entry{ID: fmt.Sprintf("sto_%d", i), Step: "plan", Title: strings.Repeat("long ", i), Asks: engine.Orchestrator})
		}
		s.Views = []engine.View{v}
		for i := range messages {
			s.Wishes = append(s.Wishes, engine.Unanswered{Item: "sto_1", Wish: engine.Wish{ID: uint64(i), From: "ann", Text: "Hold it"}})
			s.Messages = append(s.Messages, host.Line{Item: fmt.Sprintf("sto_%d", i), Title: "A lamp", What: "1 new"})
		}
		return s
	}
	said := briefOf(status(200, 50), "/factory", words)
	if n := utf8.RuneCountInString(said); n > 8000 {
		t.Errorf("the brief has %d characters", n)
	}
	if !strings.Contains(said, words) || !strings.Contains(said, "once, always, no, back") {
		t.Errorf("the words of the factory or how to ask are cut:\n%s", said)
	}
	lists := regexp.MustCompile(`(?m)^.*: (\d+)\n((?:- .*\n)+)and (\d+) more: satelle status$`).FindAllStringSubmatch(said, -1)
	if len(lists) != 3 {
		t.Fatalf("%d lists count what does not fit:\n%s", len(lists), said)
	}
	for i, total := range []int{200, 50, 50} {
		more, err := strconv.Atoi(lists[i][3])
		if shown := strings.Count(lists[i][2], "\n"); err != nil || lists[i][1] != fmt.Sprint(total) || shown+more != total {
			t.Errorf("of %d it shows %d and counts %s:\n%s", total, shown, lists[i][3], lists[i][0])
		}
	}
	if said = briefOf(status(2, 1), "/factory", ""); strings.Contains(said, " more: ") || strings.Count(said, "\n- sto_") != 3 {
		t.Errorf("of a few the brief says\n%s", said)
	}
}

func TestTheWordsOfAFactoryAreInTheBriefOnceTheyAreApplied(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	without := w.brief(w.factory)
	w.write(w.path("skills/session.md"), "Ask before a deploy.\nThen wait.\n")
	w.edit("satelle.toml", "[machine]", "[session]\nskill = \"session\"\n\n[machine]")
	w.commit(w.factory, "Words for a session")
	if said := w.brief(w.factory); said != without {
		t.Errorf("before it is applied the brief became\n%s", said)
	}
	w.ok("apply")
	if said := w.brief(w.factory); strings.Replace(said, "\nAsk before a deploy.\nThen wait.\n", "", 1) != without || said == without {
		t.Errorf("once applied the brief is\n%s", said)
	}
}

func TestCheckRefusesWordsForASessionThatAreMissingOrTooLong(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("satelle.toml", "[machine]", "[session]\nskill = \"session\"\n\n[machine]")
	w.refused(`satelle.toml: session names skill "session", and skills/ does not hold session.md`, "check")
	w.write(w.path("skills/session.md"), strings.Repeat("é", 4001))
	w.refused(`satelle.toml: session names skill "session", which has 4001 characters, and 4000 are the most`, "check")
	w.write(w.path("skills/session.md"), strings.Repeat("é", 4000))
	w.ok("check")
}

type harness struct {
	Hooks map[string][]struct {
		Matcher *string
		Hooks   []struct{ Type, Command string }
	}
}

func (w *world) harness(dir string) (h harness) {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".claude/settings.json"))
	w.must(err)
	w.must(json.Unmarshal(data, &h))
	return h
}

func TestTheInstalledHookGivesTheBriefAtTheStartAndAfterCompaction(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	linked := filepath.Join(filepath.Dir(w.factory), "linked")
	w.git(w.factory, "worktree", "add", "--quiet", linked)
	if out, fault, err := w.in(linked, w.env, w.program, "claude", "install", "brief"); err != nil {
		t.Fatalf("%v\n%s%s", err, out, fault)
	}
	if changed := w.git(w.factory, "status", "--porcelain"); changed != "" || len(w.harness(linked).Hooks) != 1 {
		t.Errorf("from the worktree of a story it changed the factory itself:\n%s", changed)
	}
	w.contains(w.ok("claude", "install", "brief"), filepath.Join(w.factory, ".claude/settings.json"), "commit that file")
	w.contains(w.ok("claude", "install", "brief"), "nothing to change")
	groups := w.harness(w.factory).Hooks["SessionStart"]
	if len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" {
		t.Fatalf("at the start of a session run %+v", groups)
	}
	env := append(slices.Clone(w.env), "CLAUDECODE=1")
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	env[i] = "PATH=" + filepath.Dir(w.program) + ":" + strings.TrimPrefix(env[i], "PATH=")
	out, fault, err := w.in(w.factory, env, "sh", "-c", groups[0].Hooks[0].Command)
	if err != nil || out != w.brief(w.factory) || !strings.Contains(out, "satelle ask ITEM FILE") {
		t.Errorf("the hook gives the session: %v\n%s%s", err, out, fault)
	}
}

func TestCheckNamesDeadHooksUntilTheyAreReplaced(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := filepath.Join(w.factory, ".claude/settings.json")
	w.write(file, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook-v2 claude Stop"},{"type":"command","command":"satelle story ls"},{"type":"command","command":"satelle claude install brief"}]}],
		"SessionEnd":[{"hooks":[{"type":"command","command":"satelle story gone"}]}]}}`)
	notes := func() (list []string) {
		t.Helper()
		for line := range strings.Lines(w.ok("check")) {
			if strings.Contains(line, "the hook of ") {
				list = append(list, strings.TrimSpace(line))
			}
		}
		return list
	}
	want := []string{
		"note: .claude/settings.json: the hook of Stop calls satelle hook-v2 claude Stop, which this program does not have: satelle claude install brief replaces it",
		"note: .claude/settings.json: the hook of SessionEnd calls satelle story gone, which this program does not have: satelle claude install brief replaces it",
	}
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("check names %q", got)
	}
	w.contains(w.ok("claude", "install", "brief"), "took away the hook of Stop that calls satelle hook-v2 claude Stop\n", "took away the hook of SessionEnd that calls satelle story gone\n")
	if got := notes(); len(got) != 0 {
		t.Errorf("after they were replaced check names %q", got)
	}
}

func TestAnAgentThatSatelleStartsGetsNoBrief(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part briefed", part("briefed", "2", "2")+"\nbehave brief")
	w.serve()
	w.at("done", id)
	w.stop()
	if said := w.read("briefed"); said != "ended with 0\nended with 0\n" {
		t.Errorf("the agent of a step was told\n%s", said)
	}
	if said := w.brief(w.factory); !strings.Contains(said, "satelle ask ITEM FILE") {
		t.Errorf("a session that a person opens is told\n%s", said)
	}
}

const piFile = ".pi/extensions/satelle-brief.js"

const standInForPi = `import("data:text/javascript;base64," + %q).then(extension => {
	window.handlers = {};
	window.entries = [];
	window.notes = [];
	window.asked = null;
	extension.default({
		on: (event, handler) => (handlers[event] ||= []).push(handler),
		exec: (program, args) => new Promise(answer => { window.answer = answer; window.asked = [program, ...args]; }),
		sendMessage: (message, options) => entries.push({type: "custom_message", ...message, ...options}),
	});
	window.fire = event => {
		window.over = false;
		const ctx = {sessionManager: {buildContextEntries: () => [...entries]}, ui: {notify: (text, kind) => notes.push(kind + ": " + text)}};
		Promise.all(handlers[event].map(handler => handler({type: event}, ctx))).then(() => { window.over = true; });
	};
	return Object.keys(handlers).sort().map(event => event + " " + handlers[event].length);
})`

func TestASessionOfPiGetsTheBriefOnceBeforeItsFirstAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("claude", "install", "brief")
	w.ok("pi", "install", "brief")
	text, err := os.ReadFile(filepath.Join(w.factory, piFile))
	w.must(err)
	c := browsertest.NewChromium(t)
	var events []string
	c.Run(fmt.Sprintf(standInForPi, base64.StdEncoding.EncodeToString(text)), &events)
	if !slices.Equal(events, []string{"session_compact 1", "session_start 1"}) {
		t.Errorf("it listens to %q", events)
	}
	type message struct {
		Content     string
		TriggerTurn *bool
	}
	fire := func(event, dir, program string) (ran int, has []message, notes []string) {
		t.Helper()
		c.Run(fmt.Sprintf("fire(%q)", event), nil)
		for {
			var asked []string
			c.Wait("over || asked")
			c.Run("asked", &asked)
			if asked == nil {
				break
			}
			ran++
			if !slices.Equal(asked, []string{"satelle", "brief"}) {
				t.Fatalf("it runs %q", asked)
			}
			out, fault, err := w.in(dir, w.env, program, asked[1:]...)
			if err != nil && fault == "" {
				fault = err.Error()
			}
			result, err := json.Marshal(map[string]any{"stdout": out, "stderr": fault, "killed": false})
			w.must(err)
			c.Run(fmt.Sprintf("(asked = null, answer(%s))", result), nil)
		}
		c.Run("entries", &has)
		c.Run("notes", &notes)
		return ran, has, notes
	}
	brief := w.brief(w.factory)
	for _, step := range []struct {
		when, before, event string
		runs                int
	}{
		{"at the start", "", "session_start", 1},
		{"resumed with the brief in it", "", "session_start", 0},
		{"compacted with the brief kept", "", "session_compact", 0},
		{"compacted without the brief", "entries.length = 0", "session_compact", 1},
	} {
		if step.before != "" {
			c.Run(step.before, nil)
		}
		ran, has, notes := fire(step.event, w.factory, w.program)
		if ran != step.runs || len(notes) != 0 || len(has) != 1 || has[0].Content != brief || has[0].TriggerTurn == nil || *has[0].TriggerTurn {
			t.Errorf("%s satelle ran %d times, it is warned of %q and the session has %+v", step.when, ran, notes, has)
		}
	}
	c.Run("entries.length = 0", nil)
	if _, has, notes := fire("session_start", w.child, w.program); len(has) != 0 || len(notes) != 0 {
		t.Errorf("outside of a factory the session has %+v and is warned of %q", has, notes)
	}
	if _, has, notes := fire("session_start", w.factory, filepath.Join(w.stage, "missing")); len(has) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "no such file") {
		t.Errorf("without the program the session has %+v and is warned of %q", has, notes)
	}
}

func TestInstallingTheBriefForPiWritesOneFileAndASecondRunNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("claude", "install", "brief")
	w.commit(w.factory, "The brief for another program")
	file := filepath.Join(w.factory, piFile)
	w.contains(w.ok("pi", "install", "brief"), "wrote "+file, "commit that file")
	if changed := w.git(w.factory, "status", "--porcelain", "--untracked-files=all"); changed != "?? "+piFile {
		t.Errorf("it changed\n%s", changed)
	}
	first, err := os.Stat(file)
	w.must(err)
	w.contains(w.ok("pi", "install", "brief"), "nothing to change", file)
	second, err := os.Stat(file)
	w.must(err)
	if !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) {
		t.Error("the second run wrote the file again")
	}
}

func TestAProgramThatOnlyGetsTheBriefIsStillNoAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("pi", "install", "brief")
	w.ok("check")
	w.edit("agents.toml", `program = "claude"`, `program = "pi"`)
	w.refused(`.program is "pi", which Satelle has no adapter for`, "check")
}
