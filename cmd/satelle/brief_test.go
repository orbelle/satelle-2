package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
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
		`kind = "do"`, "done, cannot, back", `kind = "decide"`, "none, back", `kind = "allow"`, "once, always, no, back",
		"\nsatelle role says what the roles of machines are for, and why; this machine: lead, leads now\n")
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
	many := status(200, 50)
	many.CanRun = &host.CanRun{Takes: &engine.RoleWork{}}
	for i := range 200 {
		many.CanRun.Roles = append(many.CanRun.Roles, fmt.Sprintf("role-%d", i))
	}
	for i := range 200 {
		still := engine.Still{ID: fmt.Sprintf("sto_%d", i), Step: "plan", Nothing: i >= 197, MovedBy: engine.MovedBy{Says: "it waits for ann"}}
		many.Progress.Items = append(many.Progress.Items, still)
	}
	many.Progress.Nothing = 3
	said := briefOf(many, "/factory", words, many.Progress.Items[:100])
	if n := utf8.RuneCountInString(said); n > 8000 {
		t.Errorf("the brief has %d characters", n)
	}
	w := &world{t: t}
	w.inOrder(said, "only the status of Satelle says that it did.\n", "took, and it has not ended: 100\n- sto_0 plan: it waits for ann\n",
		"of which nothing moves 3: 200\n- sto_197: it waits for ann\n")
	if !strings.Contains(said, words) || !strings.Contains(said, "once, always, no, back") {
		t.Errorf("the words of the factory or how to ask are cut:\n%s", said)
	}
	if line := regexp.MustCompile(`(?m)^satelle role says .*this machine: lead, leads now, can run role-0, .*…$`).FindString(said); line == "" || utf8.RuneCountInString(line) > 300 {
		t.Errorf("the line on the role of a machine with many is %q:\n%s", line, said)
	}
	lists := regexp.MustCompile(`(?m)^.*: (\d+)\n((?:- .*\n)+)and (\d+) more: satelle status$`).FindAllStringSubmatch(said, -1)
	if len(lists) != 5 {
		t.Fatalf("%d lists count what does not fit:\n%s", len(lists), said)
	}
	for i, total := range []int{100, 200, 50, 50, 200} {
		more, err := strconv.Atoi(lists[i][3])
		if shown := strings.Count(lists[i][2], "\n"); err != nil || lists[i][1] != fmt.Sprint(total) || shown+more != total {
			t.Errorf("of %d it shows %d and counts %s:\n%s", total, shown, lists[i][3], lists[i][0])
		}
	}
	if said = briefOf(status(2, 1), "/factory", "", nil); strings.Contains(said, " more: ") || strings.Count(said, "\n- sto_") != 3 {
		t.Errorf("of a few the brief says\n%s", said)
	}
}

func TestTheWordsOfAFactoryAreInTheBriefOnceTheyAreApplied(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	recorded := ", in " + w.factory + "\n" + host.Goal + "\nWork that happens outside of Satelle is not recorded in it.\n\nA question to the operator is put with: "
	without := w.brief(w.factory)
	if !strings.Contains(without, recorded) {
		t.Errorf("without words of the factory the brief is\n%s", without)
	}
	w.write(w.path("skills/session.md"), "Ask before a deploy.\nThen wait.\n")
	w.edit("satelle.toml", "[machine]", "[session]\nskill = \"session\"\n\n[machine]")
	w.commit(w.factory, "Words for a session")
	if said := w.brief(w.factory); said != without {
		t.Errorf("before it is applied the brief became\n%s", said)
	}
	w.ok("apply")
	if said := w.brief(w.factory); strings.Replace(said, "\nAsk before a deploy.\nThen wait.\n", "", 1) != without || said == without || !strings.Contains(said, recorded) {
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

func (w *world) onPath() []string {
	env := slices.Clone(w.env)
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	env[i] = "PATH=" + filepath.Dir(w.program) + ":" + strings.TrimPrefix(env[i], "PATH=")
	return env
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
	out, fault, err := w.in(w.factory, append(w.onPath(), "CLAUDECODE=1"), "sh", "-c", groups[0].Hooks[0].Command)
	if err != nil || out != w.brief(w.factory) || !strings.Contains(out, "satelle ask ITEM FILE") {
		t.Errorf("the hook gives the session: %v\n%s%s", err, out, fault)
	}
}

func TestTheInstalledHookOfAgyGivesASessionTheBriefOnceAndASubagentNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("claude", "install", "brief")
	ofClaude := filepath.Join(w.factory, ".claude/settings.json")
	file := filepath.Join(w.factory, ".agents/hooks.json")
	holds := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		w.must(err)
		return string(data)
	}
	before := holds(ofClaude)
	said := w.ok("agy", "install", "brief")
	w.contains(said, "wrote "+file, "commit that file")
	if strings.Contains(said, "compacted") {
		t.Errorf("it says that the brief comes again:\n%s", said)
	}
	made := holds(file)
	w.contains(w.ok("agy", "install", "brief"), file, "nothing to change")
	if holds(file) != made || holds(ofClaude) != before {
		t.Errorf("run again, or for another program, it changed a file:\n%s\n%s", holds(file), holds(ofClaude))
	}
	var hooks map[string]map[string][]struct{ Type, Command string }
	w.must(json.Unmarshal([]byte(made), &hooks))
	starts := hooks["satelle"]["SessionStart"]
	if len(hooks) != 1 || len(hooks["satelle"]) != 1 || len(starts) != 1 || starts[0].Type != "command" {
		t.Fatalf("the hooks of agy are\n%s", made)
	}
	hook := func(conversation, root string) string {
		t.Helper()
		out, fault, err := w.in(filepath.Dir(file), w.onPath(), "sh", "-c", `printf '{"conversationId":"%s","rootConversationId":"%s"}' "$1" "$2" | { `+starts[0].Command+`; }`, "sh", conversation, root)
		if err != nil || fault != "" {
			t.Fatalf("the hook ends with %v\n%s", err, fault)
		}
		return out
	}
	var given struct {
		InjectSteps []struct {
			SystemMessage struct{ SystemMessage string }
		}
	}
	w.must(json.Unmarshal([]byte(hook("a", "a")), &given))
	if len(given.InjectSteps) != 1 || given.InjectSteps[0].SystemMessage.SystemMessage != w.brief(w.factory) {
		t.Errorf("the hook gives a session %+v", given)
	}
	if out := hook("b", "a"); out != "" {
		t.Errorf("the hook gives a subagent\n%s", out)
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

func TestANewFactoryHasEveryHookOfEachProgram(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	source := w.factory
	for _, x := range []struct {
		name, below string
		args        []string
	}{
		{"alone", "", []string{"init"}},
		{"from", "", []string{"init", "--from", source}},
		{"below", "deep/er", []string{"init"}},
		{"from-below", "deep/er", []string{"init", "--from", source}},
	} {
		w.fresh(x.name)
		dir := filepath.Join(w.factory, x.below)
		w.must(os.MkdirAll(dir, 0o755))
		out, fault, err := w.in(dir, w.env, w.program, x.args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s%s", x.name, err, out, fault)
		}
		held := func() map[string]string {
			files := map[string]string{}
			for line := range strings.Lines(w.git(w.factory, "status", "--porcelain", "--untracked-files=all")) {
				name := strings.TrimPrefix(strings.TrimSpace(line), "?? ")
				if strings.HasPrefix(name, ".satelle/") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(w.factory, name))
				w.must(err)
				files[name] = string(data)
			}
			return files
		}
		before := held()
		if len(before) == 0 {
			t.Errorf("%s: no program has a hook:\n%s", x.name, out)
		}
		for name := range before {
			if strings.HasPrefix(name, "deep/") {
				t.Errorf("%s: it wrote %s, and not at the root", x.name, name)
			}
			w.contains(out, "wrote "+filepath.Join(w.factory, name)+":")
		}
		if said := w.ok("install", "hooks"); !strings.Contains(said, "nothing to change") || strings.Contains(said, "wrote ") {
			t.Errorf("%s: after init, install hooks says\n%s", x.name, said)
		}
		if after := held(); !maps.Equal(after, before) {
			t.Errorf("%s: install hooks made of\n%v\nthis:\n%v", x.name, before, after)
		}
	}
}

func TestInitKeepsWhatOthersWroteInTheSettingsOfAProgram(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	source := w.factory
	for name, args := range map[string][]string{"alone": {"init"}, "from": {"init", "--from", source}} {
		w.fresh(name)
		file := filepath.Join(w.factory, ".claude/settings.json")
		kept := []string{`"model": "large"`, `"permissions": {"allow": ["Bash(ls:*)"]}`}
		w.write(file, "{\n  "+kept[0]+",\n  "+kept[1]+",\n  \"hooks\": {\"Stop\":[{\"hooks\":[{\"type\":\"command\",\"command\":\"./mine.sh\"}]}]}\n}\n")
		w.contains(w.ok(args...), "wrote "+file+":")
		data, err := os.ReadFile(file)
		w.must(err)
		w.contains(string(data), kept...)
		hooks := w.harness(w.factory).Hooks
		if stop := hooks["Stop"]; len(stop) != 2 || len(stop[0].Hooks) != 1 || stop[0].Hooks[0].Type != "command" || stop[0].Hooks[0].Command != "./mine.sh" || len(hooks["SessionStart"]) != 1 {
			t.Errorf("%s: the hooks are\n%s", name, data)
		}
	}
}

func TestInitMakesTheFactoryAndNamesTheLineByWhichGitIgnoresItsHooks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	source := w.factory
	for name, args := range map[string][]string{"alone": {"init"}, "from": {"init", "--from", source}} {
		w.fresh(name)
		ignores := filepath.Join(w.factory, ".gitignore")
		w.write(ignores, "/bin/\n.claude/\n")
		made := w.ok(args...)
		_, says, found := strings.Cut(w.ok("install", "hooks"), "git ignores ")
		says, _, _ = strings.Cut(says, "\nnothing to change")
		if !found || !strings.Contains(made, "git ignores "+says) {
			t.Errorf("%s: init does not say %q:\n%s", name, says, made)
		}
		w.contains(made, "git ignores "+filepath.Join(w.factory, ".claude/settings.json"), "line 2 of "+ignores+" is .claude/\n")
		w.file("satelle.toml")
	}
}

func TestInitMakesTheFactoryAndNamesTheSettingsItLeaves(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	source := w.factory
	for name, x := range map[string]struct{ link, target string }{
		"unreadable": {},
		"file":       {".claude/settings.json", "settings.json"},
		"folder":     {".claude", ""},
		"nothing":    {".claude/settings.json", "gone.json"},
	} {
		for way, args := range map[string][]string{"alone": {"init"}, "from": {"init", "--from", source}} {
			w.fresh(name + "-" + way)
			outside := filepath.Join(w.stage, name+"-"+way)
			w.write(filepath.Join(outside, "settings.json"), "{}\n")
			file := filepath.Join(w.factory, ".claude/settings.json")
			target := filepath.Join(outside, x.target)
			if x.link == "" {
				w.write(file, "{half")
			} else {
				at := filepath.Join(w.factory, x.link)
				w.must(os.MkdirAll(filepath.Dir(at), 0o755))
				w.must(os.Symlink(target, at))
			}
			out := w.ok(args...)
			if !regexp.MustCompile(`(?m)^the hooks of claude are not installed in `+regexp.QuoteMeta(file)+`: \S`).MatchString(out) || strings.Contains(out, "wrote "+file) {
				t.Errorf("%s, %s: init says\n%s", name, way, out)
			}
			if w.file("satelle.toml") == "" || w.file(".gitignore") == "" {
				t.Errorf("%s, %s: the factory is not whole", name, way)
			}
			if x.link == "" {
				if data, err := os.ReadFile(file); err != nil || string(data) != "{half" {
					t.Errorf("%s: the file became %q, %v", way, data, err)
				}
			} else if to, err := os.Readlink(filepath.Join(w.factory, x.link)); err != nil || to != target {
				t.Errorf("%s, %s: the link leads to %q, %v", name, way, to, err)
			}
			left, err := os.ReadDir(outside)
			w.must(err)
			if data, err := os.ReadFile(filepath.Join(outside, "settings.json")); err != nil || string(data) != "{}\n" || len(left) != 1 {
				t.Errorf("%s, %s: outside there is %v with %q, %v", name, way, left, data, err)
			}
		}
	}
}

func TestCheckNamesWhatAFactoryLacksOfTheBriefUntilItIsThere(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.factory = filepath.Join(w.stage, "fresh")
	w.must(os.Mkdir(w.factory, 0o755))
	w.git(w.factory, "init", "--quiet")
	w.ok("init")
	w.must(os.RemoveAll(filepath.Join(w.factory, ".claude")))
	w.must(os.RemoveAll(filepath.Join(w.factory, ".agents")))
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
		for _, program := range host.Briefed() {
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
	w.contains(w.ok("check"), withoutAnyBrief(w.factory))
	if after := asked.Load(); after != before {
		t.Errorf("check asked the server %d times", after-before)
	}
}

func TestAnAgentThatSatelleStartsGetsNoBrief(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part briefed", part("briefed", "2", "2")+"\nbehave brief")
	w.serve()
	w.at("done", id)
	w.stop()
	if said := w.read("briefed"); said != strings.Repeat("ended with 0\n", 4) {
		t.Errorf("the agent of a step was told\n%s", said)
	}
	if said := w.brief(w.factory); !strings.Contains(said, "satelle ask ITEM FILE") {
		t.Errorf("a session that a person opens is told\n%s", said)
	}
}

const roleless = "a session did not get its role"

func (w *world) rolelessNow() (all []engine.Trouble) {
	w.t.Helper()
	return slices.DeleteFunc(w.status().Troubles, func(t engine.Trouble) bool { return !strings.Contains(t.Title, roleless) })
}

func TestTheOperatorSeesThatASessionHasNotGotItsRoleUntilOneGetsTheBrief(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text", `repository = "child"`, `category = "article"`)
	w.serve()
	shows := func(what string, wants ...string) (number uint64) {
		t.Helper()
		w.until(what, func() bool {
			all := w.rolelessNow()
			if len(all) > 1 {
				t.Fatalf("there is more than one: %+v", all)
			}
			if len(all) == 1 {
				number = all[0].ID
				text := strings.Join([]string{all[0].Kind, all[0].Title, all[0].Follows, all[0].Reason}, "\n")
				return !slices.ContainsFunc(wants, func(want string) bool { return !strings.Contains(text, want) })
			}
			return false
		})
		return number
	}
	gone := func(what string) {
		t.Helper()
		w.until(what, func() bool { return len(w.rolelessNow()) == 0 })
	}

	w.sessionNamed("s-1").ok("story", "tag", id, "--add", "big")
	first := shows("a session acted without a brief", "limit\nclaude on ", "has no hook", "satelle claude install brief", w.factory)
	w.contains(w.ok("status"), roleless, "satelle claude install brief")
	w.sessionNamed("s-2").ok("story", "tag", id, "--add", "red")
	if again := shows("another session acted without one"); again != first {
		t.Errorf("for a second session there is another limit, %d and not %d", again, first)
	}

	w.ok("install", "hooks")
	hook := w.harness(w.factory).Hooks["SessionStart"][0].Hooks[0].Command
	if out, fault, err := w.in(w.factory, w.sessionNamed("s-3").env, "sh", "-c", hook); err != nil || fault != "" || !strings.Contains(out, "satelle ask ITEM FILE") {
		t.Fatalf("the hook ends with %v\n%s%s", err, out, fault)
	}
	gone("a session got the brief from the hook")

	fourth := w.sessionNamed("s-4")
	fourth.refused("no hook that takes the brief in a form of its own", "brief", "--hook", "claude")
	if later := shows("a brief failed", "its brief did not end", "no hook that takes the brief in a form of its own"); later == first {
		t.Errorf("the limit that was over came back as %d", later)
	}
	fourth.brief(w.factory)
	gone("the session got the brief after all")

	notes := w.path("runtime/briefs")
	w.must(os.RemoveAll(notes))
	w.write(notes, "")
	w.contains(w.sessionNamed("s-5").ok("story", "tag", id, "--add", "round"), id, "cannot be noted")
	if tagged := w.entries(id, "tagged"); len(tagged) != 3 {
		t.Errorf("of three acts the ledger has %+v", tagged)
	}
}

func TestOnlyASessionThatActsIsShownAsWithoutItsRole(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text", `repository = "child"`, `category = "article"`)
	w.serve()
	w.ok("story", "tag", id, "--add", "big")
	session := w.sessionNamed("s-1")
	for _, args := range [][]string{{"status"}, {"story", "show", id}, {"begin"}, {"setting"}} {
		session.ok(args...)
	}
	for mark, refused := range map[string]string{"SATELLE_ITEM=" + id: "", "SATELLE_GATE=unit": "which only judges", "SATELLE_SESSION=s-1": "reports only through its own verdict"} {
		one := *session
		one.env = append(slices.Clone(session.env), mark)
		one.ok("status")
		one.ok("brief")
		if refused != "" {
			one.refused(refused, "story", "tag", id, "--add", "red")
		} else if made := one.story("Part two", "a text"); w.items()[made].ID != made {
			t.Errorf("the script raised no story: %q", made)
		}
	}
	other := *w
	other.env = append(slices.Clone(w.env), "GROK_SESSION_ID=g-1")
	other.ok("story", "tag", id, "--add", "round")
	w.until("the session of grok is shown", func() bool { return len(w.rolelessNow()) != 0 })
	if all := w.rolelessNow(); len(all) != 1 || !strings.HasPrefix(all[0].Title, "grok on ") {
		t.Errorf("these are shown: %+v", all)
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
