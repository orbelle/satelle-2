package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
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

const earlierHook = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"satelle brief","timeout":30}]}]}}`

func (w *world) startHook() string {
	w.t.Helper()
	h := w.harness(w.factory)
	groups := h.Hooks["SessionStart"]
	if len(h.Hooks) != 1 || len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" {
		w.t.Fatalf("the hooks are %+v", h.Hooks)
	}
	return groups[0].Hooks[0].Command
}

func (w *world) runs(command string, marks ...string) string {
	w.t.Helper()
	env := append(slices.Clone(w.env), marks...)
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	env[i] = "PATH=" + filepath.Dir(w.program) + ":" + strings.TrimPrefix(env[i], "PATH=")
	out, fault, err := w.in(w.factory, env, "sh", "-c", command)
	if err != nil || fault != "" {
		w.t.Fatalf("%s: %v\n%s", command, err, fault)
	}
	return out
}

func TestAGrokSessionIsToldToGetTheBriefBeforeItsFirstAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := filepath.Join(w.factory, ".grok/rules/satelle.md")
	w.contains(w.ok("grok", "install", "brief"), "wrote "+file, "commit that file", "only once a person has trusted the folder")
	data, err := os.ReadFile(file)
	w.must(err)
	told := string(data)
	w.contains(told, "once, before your first answer", "Do not run it again for a later prompt or for a call of a tool", "only when the context was compacted", "the heading `# Facts`")
	named := regexp.MustCompile("run `([^`]+)`").FindStringSubmatch(told)
	if named == nil {
		t.Fatalf("the file names no command to run:\n%s", told)
	}
	if out := w.runs(named[1], "GROK_SESSION_ID=s"); out != w.brief(w.factory) || !strings.Contains(out, "satelle ask ITEM FILE") {
		t.Errorf("%s gives the session\n%s", named[1], out)
	}
	w.contains(w.ok("grok", "install", "brief"), "nothing to change")
}

func TestWithBothInstalledEachProgramGetsTheBriefOnce(t *testing.T) {
	t.Parallel()
	for name, programs := range map[string][]string{"claude first": {"claude", "grok"}, "grok first": {"grok", "claude"}, "the earlier hook": {"grok"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			settings, rule := filepath.Join(w.factory, ".claude/settings.json"), filepath.Join(w.factory, ".grok/rules/satelle.md")
			if len(programs) == 1 {
				w.write(settings, earlierHook)
			}
			var said string
			for _, program := range programs {
				said = w.ok(program, "install", "brief")
			}
			if len(programs) == 1 {
				w.contains(said, "wrote "+rule, "wrote "+settings, "commit these files")
			}
			for _, program := range programs {
				w.contains(w.ok(program, "install", "brief"), "nothing to change")
			}
			hook := w.startHook()
			if out := w.runs(hook, "GROK_SESSION_ID=s", "GROK_HOOK_EVENT=session_start"); out != "" {
				t.Errorf("run by grok the hook for claude gives\n%s", out)
			}
			if out := w.runs(hook, "CLAUDECODE=1"); out != w.brief(w.factory) || out == "" {
				t.Errorf("run by claude the hook gives\n%s", out)
			}
			var files []string
			w.must(filepath.WalkDir(filepath.Join(w.factory, ".grok"), func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files = append(files, path)
				}
				return err
			}))
			if !slices.Equal(files, []string{rule}) {
				t.Errorf("for grok it wrote %q", files)
			}
		})
	}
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
	hook := w.startHook()
	if out := w.runs(hook, "CLAUDECODE=1"); out != w.brief(w.factory) || !strings.Contains(out, "satelle ask ITEM FILE") {
		t.Errorf("the hook gives the session\n%s", out)
	}
	w.write(filepath.Join(w.factory, ".claude/settings.json"), earlierHook)
	w.contains(w.ok("claude", "install", "brief"), "commit that file")
	if now := w.startHook(); now != hook {
		t.Errorf("the earlier hook became %q and not %q", now, hook)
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

func TestCheckNamesWhatAFactoryLacksOfTheBriefUntilItIsThere(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.factory = filepath.Join(w.stage, "fresh")
	w.must(os.Mkdir(w.factory, 0o755))
	w.git(w.factory, "init", "--quiet")
	w.ok("init")
	w.write(w.path("scripts/build"), "#!/bin/sh\n")
	w.must(os.Chmod(w.path("scripts/build"), 0o755))
	w.write(w.path("workflows/small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"build\"\npass = \"last\"\n[steps.last]\nend = true\n[[workflows.rule]]\nworkflow = \"small\"\n")
	w.commit(w.factory, "Start")
	w.ok("apply")
	linked := filepath.Join(w.stage, "linked")
	w.git(w.factory, "worktree", "add", "--quiet", linked)
	says := func(dir, notes string) {
		t.Helper()
		if got := w.ok("check", dir); got != notes+dir+" can be applied" {
			t.Errorf("of %s check says\n%s", dir, got)
		}
	}
	installs := func(dir string) {
		t.Helper()
		for _, program := range []string{"claude", "grok"} {
			if out, fault, err := w.in(dir, w.env, w.program, program, "install", "brief"); err != nil {
				t.Fatalf("%v\n%s%s", err, out, fault)
			}
		}
	}
	says(w.factory, withoutBrief(w.factory))
	says(linked, withoutBrief(linked))
	installs(linked)
	says(linked, withoutSkill)
	says(w.factory, withoutBrief(w.factory))
	installs(w.factory)
	says(w.factory, withoutSkill)
	w.write(w.path("skills/session.md"), "Ask before a deploy.\n")
	data, err := os.ReadFile(w.path("satelle.toml"))
	w.must(err)
	w.write(w.path("satelle.toml"), string(data)+"\n[session]\nskill = \"session\"\n")
	says(w.factory, "")
}

func TestCheckAsksTheServerNothingForWhatTheBriefLacks(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	var asked atomic.Int64
	front := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		server.answers.ServeHTTP(rw, r)
	}))
	t.Cleanup(front.Close)
	server.names(front.URL)
	w.ok("login", front.URL)
	w.ok("join", "--as", "lead", "--no-service")
	before := asked.Load()
	if before == 0 {
		t.Fatal("the machine did not reach the server that counts")
	}
	w.contains(w.ok("check"), withoutBrief(w.factory))
	if after := asked.Load(); after != before {
		t.Errorf("check asked the server %d times", after-before)
	}
}

func TestAnAgentThatSatelleStartsGetsNoBrief(t *testing.T) {
	t.Parallel()
	for _, program := range []string{"claude", "grok"} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "agents.toml", "program = \"claude\"\nmodel = \"coder-model\"", "program = \""+program+"\"\nmodel = \"coder-model\"")
			if program == "grok" {
				w.ok("grok", "install", "brief")
				w.commit(w.factory, "The brief for grok")
			}
			id := w.story("Part briefed", part("briefed", "2", "2")+"\nbehave brief")
			w.serve()
			w.at("done", id)
			w.stop()
			if !strings.Contains(w.read("notes"), "session "+program+" "+id+" code/ ") {
				t.Errorf("%s did not do the step:\n%s", program, w.read("notes"))
			}
			if said := w.read("briefed"); said != "ended with 0\nended with 0\n" {
				t.Errorf("the agent of a step was told\n%s", said)
			}
			if said := w.brief(w.factory); !strings.Contains(said, "satelle ask ITEM FILE") {
				t.Errorf("a session that a person opens is told\n%s", said)
			}
		})
	}
}
