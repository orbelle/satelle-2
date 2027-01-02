package factory_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	oldLine = `d=\"$CLAUDE_PROJECT_DIR/.satelle/runtime\"; bin=; [ -r \"$d/hook-binary\" ] && read -r bin < \"$d/hook-binary\"; [ -z \"$bin\" ] && bin=\"$SATELLE_BIN\"; bin=\"${bin:-satelle}\"; ` +
		`p=$(command -v \"$bin\" 2>/dev/null) || exit 0; if command -v timeout >/dev/null 2>&1; then timeout -k 1 8 \"$p\" HOOK claude EVENT >\"$t\" 2>/dev/null; else \"$p\" HOOK claude EVENT >\"$t\" 2>/dev/null; fi; exit 0`
	opening = `{
	"model" : "opus",   "permissions": {"deny": ["Read(./.env)"]},
	"hooks": `
	closing = `,
	"env": { "A":"<1>" }  }
`
)

func oldHook(command, event string) string {
	return `{"type":"command","command":"` + strings.NewReplacer("HOOK", command, "EVENT", event).Replace(oldLine) + `","timeout":10}`
}

func hasStatus(words []string) bool {
	return len(words) == 0 || words[0] == "status" || words[0] == "brief"
}

func checkout(t *testing.T, settings string) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	hosttest.Write(t, filepath.Join(dir, factory.Folder, factory.ConfigFile), "")
	file = filepath.Join(dir, claudeFile)
	hosttest.Write(t, file, settings)
	return dir, file
}

func checkoutOfAgy(t *testing.T, settings string) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	hosttest.Write(t, filepath.Join(dir, factory.Folder, factory.ConfigFile), "")
	file = filepath.Join(dir, agyFile)
	hosttest.Write(t, file, settings)
	return dir, file
}

func TestOnlyHooksOfSatelleThatCallAMissingCommandAreReplaced(t *testing.T) {
	testutil.Beside(t)
	others := []string{
		`{"type":"command","command":"satelle status"}`,
		`{"type":"command","command":"./lint.sh && satelle hook gate"}`,
		`{"type":"command","command":"echo satelle hook gate","timeout":7.50}`,
		`{"type":"command","command":"satelle hook gate > log"}`,
		`{"type":"command","command":"satelle $(cat what)"}`,
		`{"type":"command","command":"/opt/not-satelle hook gate"}`,
		`{"type":"command","command":"cat .satelle/runtime/hook-binary <&2 # é"}`,
		`{"type":"prompt","prompt":"satelle hook gate"}`,
	}
	dir, file := checkout(t, opening+`{
		"Stop": [{"hooks":[`+oldHook("hook-v2", "Stop")+`]}],
		"PreToolUse": [{"matcher":"Bash","hooks":[`+others[0]+`,{"type":"command","command":"satelle hook gate --harness claude"},`+others[1]+`]}, {"hooks":[`+oldHook("hook", "PreToolUse")+`]}],
		"SessionStart": [{"hooks":[`+oldHook("hook-v2", "SessionStart")+`,`+others[2]+`]}, {"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}],
		"SessionEnd": [{"hooks":[{"type":"command","command":"\"$HOME/my bin/satelle\" 'hook' end"},`+strings.Join(others[3:], ",")+`]}]
	}`+closing)
	b, err := factory.InstallBrief(dir, "claude", hasStatus)
	hosttest.Must(t, err)
	var taken []string
	for _, h := range b.Taken {
		taken = append(taken, h.Event+": "+h.Calls)
	}
	want := []string{"Stop: satelle hook-v2 claude Stop", "PreToolUse: satelle hook gate --harness claude", "PreToolUse: satelle hook claude PreToolUse",
		"SessionStart: satelle hook-v2 claude SessionStart", "SessionStart: satelle brief", "SessionEnd: satelle hook end"}
	if !b.Changed || !slices.Equal(taken, want) {
		t.Errorf("it took away %q", taken)
	}
	made := hosttest.Read(t, dir, claudeFile)
	inside, starts := strings.CutPrefix(made, opening)
	inside, ends := strings.CutSuffix(inside, closing)
	if !starts || !ends {
		t.Fatalf("what is outside of hooks changed:\n%s", made)
	}
	hooks := `{"PreToolUse":[{"matcher":"Bash","hooks":[` + others[0] + `,` + others[1] + `]}],` +
		`"SessionStart":[{"hooks":[` + others[2] + `]},{"hooks":[` + factory.BriefHook + `]}],"SessionEnd":[{"hooks":[` + strings.Join(others[3:], ",") + `]}]}`
	if !factory.SameJSON([]byte(inside), []byte(hooks)) || strings.Index(inside, "PreToolUse") > strings.Index(inside, "SessionStart") || !strings.Contains(inside, "7.50") {
		t.Errorf("the hooks are now\n%s", inside)
	}
	info, err := os.Stat(file)
	hosttest.Must(t, err)
	b, err = factory.InstallBrief(dir, "claude", hasStatus)
	hosttest.Must(t, err)
	again, err := os.Stat(file)
	hosttest.Must(t, err)
	if b.Changed || !os.SameFile(info, again) || hosttest.Read(t, dir, claudeFile) != made {
		t.Errorf("run again it changes the file:\n%s", hosttest.Read(t, dir, claudeFile))
	}
	if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 0 {
		t.Errorf("it still names %q", notes)
	}
}

func TestOnlyWhatSatelleWroteInTheHooksOfAgyIsReplaced(t *testing.T) {
	testutil.Beside(t)
	const before = `{
	"lint" : {"SessionStart":[ {"command":"satelle brief --hook agy"} ],   "enabled": false},
	"satelle": `
	const after = `,
	"reminder": { "PreInvocation":[{"command":"./<remind>.sh","timeout":7.50}] }  }
`
	const status = `{"command":"satelle status"}`
	const own = `{"type":"command","command":"./greet.sh && satelle brief","timeout":7.50}`
	const stop = `"Stop":[{"command":"satelle hook gate"}]`
	dir, file := checkoutOfAgy(t, before+`{`+stop+`, "SessionStart": [`+status+`, {"command":"satelle hook gate"}, {"type":"command","command":"satelle brief"}, `+own+`]}`+after)
	if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 1 || !strings.Contains(notes[0], agyFile+": the hook of SessionStart calls satelle hook gate") || !strings.Contains(notes[0], "satelle agy install brief") {
		t.Errorf("before it is installed the check names %q", notes)
	}
	b, err := factory.InstallBrief(dir, "agy", hasStatus)
	hosttest.Must(t, err)
	if want := []factory.Hook{{Event: "SessionStart", Calls: "satelle hook gate"}, {Event: "SessionStart", Calls: "satelle brief"}}; !b.Changed || !slices.Equal(b.Taken, want) {
		t.Errorf("it took away %q", b.Taken)
	}
	made := hosttest.Read(t, dir, agyFile)
	inside, starts := strings.CutPrefix(made, before)
	inside, ends := strings.CutSuffix(inside, after)
	if !starts || !ends {
		t.Fatalf("what is outside of the hook satelle changed:\n%s", made)
	}
	want := `{` + stop + `,"SessionStart":[` + status + `,` + own + `,{"type":"command","command":"satelle brief --hook agy","timeout":30}]}`
	if !factory.SameJSON([]byte(inside), []byte(want)) || !strings.Contains(inside, "7.50") {
		t.Errorf("the hook satelle is now\n%s", inside)
	}
	info, err := os.Stat(file)
	hosttest.Must(t, err)
	b, err = factory.InstallBrief(dir, "agy", hasStatus)
	hosttest.Must(t, err)
	again, err := os.Stat(file)
	hosttest.Must(t, err)
	if b.Changed || !os.SameFile(info, again) || hosttest.Read(t, dir, agyFile) != made {
		t.Errorf("run again it changes the file:\n%s", hosttest.Read(t, dir, agyFile))
	}
	if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 0 {
		t.Errorf("it still names %q", notes)
	}
}

func TestHarnessSettingsThatCannotBeReadAreLeft(t *testing.T) {
	testutil.Beside(t)
	refused := func(program, dir, file, settings string) {
		t.Helper()
		_, err := factory.InstallBrief(dir, program, hasStatus)
		hosttest.Holds(t, err, file)
		hosttest.Holds(t, err, "left as it is")
		if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 1 || !strings.Contains(notes[0], file) {
			t.Errorf("of %q the check says %q", settings, notes)
		}
		if now := hosttest.Read(t, filepath.Dir(file), filepath.Base(file)); now != settings {
			t.Errorf("%q became %q", settings, now)
		}
	}
	for _, settings := range []string{`{"hooks": {`, `[]`, ``, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`, `{"hooks": {"Stop": [{"matcher": "x"}]}}`, `{"hooks": {"Stop": [{"hooks": ["satelle hook"]}]}}`} {
		dir, file := checkout(t, settings)
		refused("claude", dir, file, settings)
	}
	for _, settings := range []string{`{"satelle": {`, `[]`, `{"satelle": []}`, `{"satelle": {"SessionStart": {}}}`, `{"satelle": {"SessionStart": ["satelle brief"]}}`} {
		dir, file := checkoutOfAgy(t, settings)
		refused("agy", dir, file, settings)
	}
	for program, made := range map[string]func(*testing.T, string) (string, string){"claude": checkout, "agy": checkoutOfAgy} {
		dir, file := made(t, "")
		elsewhere := filepath.Join(t.TempDir(), "settings.json")
		hosttest.Write(t, elsewhere, "{}")
		hosttest.Must(t, os.Remove(file))
		hosttest.Must(t, os.Symlink(elsewhere, file))
		refused(program, dir, file, "{}")
	}

	const off = `{"satelle": {"enabled": false, "SessionStart": [{"command": "satelle hook gate"}]}}`
	dir, file := checkoutOfAgy(t, off)
	_, err := factory.InstallBrief(dir, "agy", hasStatus)
	hosttest.Holds(t, err, file+" is left as it is")
	hosttest.Holds(t, err, "switched off")
	if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 0 || hosttest.Read(t, dir, agyFile) != off {
		t.Errorf("of a hook that is switched off the check says %q, and the file is\n%s", notes, hosttest.Read(t, dir, agyFile))
	}

	outside := t.TempDir()
	dir, _ = checkout(t, "{}")
	hosttest.Must(t, os.Symlink(outside, filepath.Join(dir, ".grok")))
	_, err = factory.InstallOwns(dir, "grok")
	hosttest.Holds(t, err, "left as it is")
	if factory.Exists(filepath.Join(outside, "hooks")) {
		t.Error("it wrote through a link to a place outside of the checkout")
	}

	dir, _ = checkout(t, "{}")
	work := filepath.Join(dir, factory.Folder, "runtime/work/sto_1")
	hosttest.Must(t, os.MkdirAll(work, 0o755))
	_, err = factory.InstallBrief(work, "claude", hasStatus)
	hosttest.Holds(t, err, "is a work folder of the factory")
	if now := hosttest.Read(t, dir, claudeFile); now != "{}" {
		t.Errorf("from the work folder of another repository it wrote %q", now)
	}
}

func TestAnExtensionOfPiThatSatelleDidNotWriteIsLeft(t *testing.T) {
	testutil.Beside(t)
	const (
		brief    = ".pi/extensions/satelle-brief.js"
		mine     = ".pi/extensions/mine.ts"
		index    = ".pi/extensions/index.ts"
		manifest = ".pi/extensions/package.json"
		settings = ".pi/settings.json"
	)
	with := func(files map[string]string) (dir string) {
		t.Helper()
		dir, _ = checkout(t, "{}")
		for name, text := range files {
			hosttest.Write(t, filepath.Join(dir, name), text)
		}
		return dir
	}
	stay := func(dir string, files map[string]string) {
		t.Helper()
		for name, text := range files {
			if now := hosttest.Read(t, dir, name); now != text {
				t.Errorf("%s was %q and is %q", name, text, now)
			}
		}
	}
	for _, files := range []map[string]string{
		{mine: "export default 1", settings: `{ "theme":"light" }`},
		{manifest: `{"name":"mine"}`},
		{manifest: `{"pi":{"extensions":["gone.ts"]}}`},
		{mine: "export default 1", manifest: `{"pi":{"extensions":["./mine.ts","./satelle-brief.js"]}}`},
	} {
		dir := with(files)
		for _, changes := range []bool{true, false} {
			b, err := factory.InstallBrief(dir, "pi", hasStatus)
			hosttest.Must(t, err)
			if b.Changed != changes || b.Path != filepath.Join(dir, brief) {
				t.Errorf("beside %q it did %+v", files, b)
			}
		}
		stay(dir, files)
	}
	ours := hosttest.Read(t, func() string {
		dir := with(nil)
		_, err := factory.InstallBrief(dir, "pi", hasStatus)
		hosttest.Must(t, err)
		return dir
	}(), brief)
	for _, c := range []struct {
		says  string
		files map[string]string
	}{
		{"left as it is", map[string]string{brief: "export default 1"}},
		{"left as it is", map[string]string{brief: ""}},
		{"left as it is", map[string]string{brief: ours + "// mine"}},
		{index, map[string]string{index: "export default 1"}},
		{manifest, map[string]string{mine: "export default 1", manifest: `{"pi":{"extensions":["./mine.ts"]}}`}},
	} {
		dir := with(c.files)
		_, err := factory.InstallBrief(dir, "pi", hasStatus)
		hosttest.Holds(t, err, c.says)
		hosttest.Holds(t, err, filepath.Join(dir, brief))
		stay(dir, c.files)
		if _, had := c.files[brief]; !had && factory.Exists(filepath.Join(dir, brief)) {
			t.Errorf("beside %q it wrote the file that pi would not load", c.files)
		}
		if notes := factory.DeadHooks(dir, hasStatus); len(notes) != 0 {
			t.Errorf("beside %q the check says %q", c.files, notes)
		}
	}
	for _, inside := range []string{"", "extensions"} {
		dir, elsewhere := with(nil), t.TempDir()
		hosttest.Must(t, os.MkdirAll(filepath.Join(elsewhere, inside), 0o755))
		hosttest.Must(t, os.Symlink(elsewhere, filepath.Join(dir, ".pi")))
		_, err := factory.InstallBrief(dir, "pi", hasStatus)
		hosttest.Holds(t, err, "is a link to a place outside of")
		if factory.Exists(filepath.Join(elsewhere, "extensions/satelle-brief.js")) {
			t.Error("it wrote through a link to a place outside of the checkout")
		}
	}
}

func TestABriefIsLackingOnlyForAProgramThatIsUsedOrFound(t *testing.T) {
	const (
		stands  = "#!/bin/sh\n"
		byHand  = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}]}}`
		dead    = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]}}`
		besides = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}],"SessionStart":[{"hooks":[` + factory.BriefHook + `]}]}}`
	)
	real, err := exec.LookPath("git")
	hosttest.Must(t, err)
	uses := func(program string) string {
		return "[agents.coder]\nprogram = \"" + program + "\"\nmodel = \"m\"\nfamily = \"f\"\nlimit = \"1h\"\n"
	}
	for _, c := range []struct {
		name, settings, agents string
		onPath, tool, linked   bool
		lacks                  bool
	}{
		{name: "used", settings: "{}", agents: uses("claude"), lacks: true},
		{name: "on the PATH", settings: "{}", onPath: true, lacks: true},
		{name: "a tool of the factory", settings: "{}", tool: true, lacks: true},
		{name: "a tool of the factory, seen from a worktree", settings: "{}", tool: true, linked: true, lacks: true},
		{name: "only a dead hook", settings: dead, onPath: true, lacks: true},
		{name: "neither used nor found", settings: "{}"},
		{name: "only another program is used", settings: "{}", agents: uses("grok")},
		{name: "a brief written by hand", settings: byHand, onPath: true},
		{name: "a brief beside a dead hook", settings: besides, onPath: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			hosttest.Must(t, os.Symlink(real, filepath.Join(bin, "git")))
			t.Setenv("PATH", bin)
			dir, _ := checkout(t, c.settings)
			hosttest.Write(t, filepath.Join(dir, factory.Folder, factory.ConfigFile), "name = \"trial\"\n[session]\nskill = \"session\"\n")
			hosttest.Write(t, filepath.Join(dir, factory.Folder, factory.AgentsFile), c.agents)
			for at, there := range map[string]bool{filepath.Join(bin, "claude"): c.onPath, filepath.Join(dir, factory.Folder, "runtime/tools/bin/claude"): c.tool} {
				if there {
					hosttest.Write(t, at, stands)
					hosttest.Must(t, os.Chmod(at, 0o755))
				}
			}
			if c.linked {
				hosttest.Git(t, dir, "init", "--quiet")
				hosttest.Git(t, dir, "add", claudeFile, factory.Folder+"/"+factory.ConfigFile, factory.Folder+"/"+factory.AgentsFile)
				hosttest.Git(t, dir, "commit", "--quiet", "-m", "Start")
				linked := filepath.Join(t.TempDir(), "linked")
				hosttest.Git(t, dir, "worktree", "add", "--quiet", linked)
				dir = linked
			}
			var want []string
			if c.lacks {
				want = []string{filepath.Join(dir, claudeFile) + ": no hook gives a session of claude the brief: satelle claude install brief, run in that checkout, adds it"}
			}
			if notes := factory.BriefLacks(dir); !slices.Equal(notes, want) {
				t.Errorf("it names %q", notes)
			}
		})
	}
}

func theirs(t *testing.T, all []factory.Installed, err error, program string) factory.Installed {
	t.Helper()
	hosttest.Must(t, err)
	at := slices.IndexFunc(all, func(i factory.Installed) bool { return i.Program == program })
	if at < 0 {
		t.Fatalf("nothing is said of %s: %+v", program, all)
	}
	return all[at]
}

func TestAnEarlierFormOfEachHookIsReplacedAndWhatOthersWroteStays(t *testing.T) {
	testutil.Beside(t)
	const (
		lint    = `{"type":"command","command":"./lint.sh","timeout":7.50}`
		among   = `{"type":"command","command":"satelle may-change || ./tell.sh"}`
		greets  = `{"type":"command","command":"./greet.sh && satelle brief"}`
		prompts = `{"type":"prompt","prompt":"satelle may-change || exit 1"}`
		local   = `{"hooks":{"PreToolUse":[{"hooks":[` + ownsHook + `]}]}}`
	)
	dir, _ := checkout(t, opening+`{
		"SessionStart": [{"hooks":[`+oldHook("hook-v2", "SessionStart")+`,`+greets+`]}, {"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}, {"hooks":[{"type":"command","command":"/opt/bin/satelle brief","timeout":30}]}],
		"PreToolUse": [{"matcher":"Bash","hooks":[`+ownsHook+`,`+lint+`]}, {"matcher":"Bash|Monitor","hooks":[{"type":"command","command":"satelle may-change"},`+among+`]}, {"hooks":[{"type":"command","command":"/opt/bin/satelle may-change || exit 1","timeout":5},`+prompts+`]}]
		,"Stop": [{"hooks":[{"type":"command","command":"satelle may-stop"},`+lint+`]}]
	}`+closing)
	hosttest.Write(t, filepath.Join(dir, ".claude/settings.local.json"), local)
	hosttest.Git(t, dir, "init", "--quiet")
	all, err := factory.InstallHooks(t.Context(), dir, hasStatus)
	did := theirs(t, all, err, "claude")
	hosttest.Must(t, did.Err)
	brief, owns := factory.Hook{Event: "SessionStart", Calls: "satelle brief"}, factory.Hook{Event: "PreToolUse", Calls: "satelle may-change"}
	if want := []factory.Hook{{Event: "SessionStart", Calls: "satelle hook-v2 claude SessionStart"}, brief, brief, owns, {Event: "Stop", Calls: "satelle may-stop"}, owns, owns}; !did.Changed || !slices.Equal(did.Taken, want) {
		t.Errorf("it took away %+v", did.Taken)
	}
	made := hosttest.Read(t, dir, claudeFile)
	inside, starts := strings.CutPrefix(made, opening)
	inside, ends := strings.CutSuffix(inside, closing)
	want := `{"SessionStart":[{"hooks":[` + greets + `]},{"hooks":[` + factory.BriefHook + `]}],` +
		`"PreToolUse":[{"matcher":"Bash","hooks":[` + lint + `]},{"matcher":"Bash|Monitor","hooks":[` + among + `]},{"hooks":[` + prompts + `]},{"matcher":"Bash|Monitor","hooks":[` + ownsHook + `]}],` +
		`"Stop":[{"hooks":[` + lint + `]},{"hooks":[` + stopHook + `]}]}`
	if !starts || !ends || !factory.SameJSON([]byte(inside), []byte(want)) || !strings.Contains(inside, "7.50") {
		t.Errorf("the settings are now\n%s", made)
	}
	if now := hosttest.Read(t, dir, ".claude/settings.local.json"); now != local {
		t.Errorf("the settings of this machine became\n%s", now)
	}
}

func TestEveryHookOfEveryProgramIsInstalledAndAFileThatCannotBeReadStopsNoOther(t *testing.T) {
	const third = `{"type":"command","command":"satelle status","timeout":9}`
	made := func(file string, more ...factory.HookLine) *factory.Hooks {
		return &factory.Hooks{File: file, Key: "hooks", Each: slices.Concat(factory.Hooked["claude"].Each, more), Change: factory.ClaudeHooks}
	}
	for name, use := range map[string]*factory.Hooks{
		"aaa-broken": made(".broken/settings.json"),
		"zzz-later":  made(".later/settings.json", factory.HookLine{Name: "third", Event: "SessionEnd", Handler: third, Calls: []string{"status"}}),
	} {
		factory.Hooked[name] = use
		t.Cleanup(func() { delete(factory.Hooked, name) })
	}
	dir, _ := checkout(t, "{}")
	hosttest.Git(t, dir, "init", "--quiet")
	broken := filepath.Join(dir, ".broken/settings.json")
	hosttest.Write(t, broken, "{half")
	all, err := factory.InstallHooks(t.Context(), dir, hasStatus)
	bad := theirs(t, all, err, "aaa-broken")
	hosttest.Holds(t, bad.Err, broken)
	hosttest.Holds(t, bad.Err, "left as it is")
	if bad.Changed || hosttest.Read(t, dir, ".broken/settings.json") != "{half" {
		t.Errorf("the file that cannot be read became %q", hosttest.Read(t, dir, ".broken/settings.json"))
	}
	both := `"SessionStart":[{"hooks":[` + factory.BriefHook + `]}],"PreToolUse":[{"matcher":"Bash|Monitor","hooks":[` + ownsHook + `]}],"Stop":[{"hooks":[` + stopHook + `]}]`
	for program, want := range map[string]struct {
		file, hooks string
		names       []string
	}{
		"claude":    {claudeFile, both, []string{"brief", "owns", "stop"}},
		"zzz-later": {".later/settings.json", both + `,"SessionEnd":[{"hooks":[` + third + `]}]`, []string{"brief", "owns", "stop", "third"}},
	} {
		did := theirs(t, all, err, program)
		hosttest.Must(t, did.Err)
		if !did.Changed || !slices.Equal(did.Hooks, want.names) || did.Path != filepath.Join(dir, want.file) {
			t.Errorf("of %s it says %+v", program, did)
		}
		if now := hosttest.Read(t, dir, want.file); !factory.SameJSON([]byte(now), []byte(`{"hooks":{`+want.hooks+`}}`)) {
			t.Errorf("the hooks of %s are\n%s", program, now)
		}
	}
}

func TestTheLineByWhichGitIgnoresTheHooksIsNamed(t *testing.T) {
	for _, c := range []struct {
		name, below, file, text string
		line, says              string
		tracked                 bool
	}{
		{name: "the ignore file of the repository", file: ".gitignore", text: "/bin/\n\n.claude/\n", line: "3", says: ".claude/"},
		{name: "one in the folder", file: ".claude/.gitignore", text: "*.json\n", line: "1", says: "*.json"},
		{name: "one of this clone", file: ".git/info/exclude", text: "# mine\n/.claude\n", line: "2", says: "/.claude"},
		{name: "one of the person", file: "OUTSIDE", text: "*.log\n**/.claude/settings.json\n", line: "2", says: "**/.claude/settings.json"},
		{name: "a factory in a folder of the repository", below: "tools/[factory]", file: ".gitignore", text: ".claude/\n", line: "1", says: ".claude/"},
		{name: "a later line that has no effect", file: ".gitignore", text: ".claude/\n!.claude/settings.json\n", line: "1", says: ".claude/"},
		{name: "a later line that lets it in", file: ".gitignore", text: ".claude/*\n!.claude/settings.json\n"},
		{name: "a file that git tracks", file: ".gitignore", text: ".claude/\n", tracked: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := hosttest.AtHome(t)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			outside, config := filepath.Join(home, "ignored"), filepath.Join(home, ".gitconfig")
			t.Setenv("GIT_CONFIG_GLOBAL", config)
			hosttest.Write(t, config, "[user]\n\tname = Tester\n\temail = tester@example.com\n[core]\n\texcludesFile = "+outside+"\n")
			top, err := filepath.EvalSymlinks(t.TempDir())
			hosttest.Must(t, err)
			hosttest.Git(t, top, "init", "--quiet")
			dir := filepath.Join(top, c.below)
			hosttest.Write(t, filepath.Join(dir, factory.Folder, factory.ConfigFile), "")
			if c.tracked {
				hosttest.Write(t, filepath.Join(dir, claudeFile), "{}")
				hosttest.Git(t, top, "add", "--all")
			}
			file := filepath.Join(top, c.file)
			if c.file == "OUTSIDE" {
				file = outside
			}
			hosttest.Write(t, file, c.text)
			for _, changes := range []bool{true, false} {
				all, err := factory.InstallHooks(t.Context(), dir, hasStatus)
				did := theirs(t, all, err, "claude")
				hosttest.Must(t, did.Err)
				if did.Changed != changes {
					t.Fatalf("that it changed the file is %v", did.Changed)
				}
				if c.line == "" {
					if did.Ignored != nil {
						t.Errorf("it names %+v", *did.Ignored)
					}
					continue
				}
				if want := (factory.Ignoring{File: file, Line: c.line, Text: c.says}); did.Ignored == nil || *did.Ignored != want {
					t.Errorf("it names %+v, and not %+v", did.Ignored, want)
				}
			}
		})
	}
}

const agyFile = ".agents/hooks.json"
