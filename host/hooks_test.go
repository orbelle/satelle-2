package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	agyFile = ".agents/hooks.json"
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
	write(t, filepath.Join(dir, folder, configFile), "")
	file = filepath.Join(dir, claudeFile)
	write(t, file, settings)
	return dir, file
}

func checkoutOfAgy(t *testing.T, settings string) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	write(t, filepath.Join(dir, folder, configFile), "")
	file = filepath.Join(dir, agyFile)
	write(t, file, settings)
	return dir, file
}

func TestOnlyHooksOfSatelleThatCallAMissingCommandAreReplaced(t *testing.T) {
	t.Parallel()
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
	b, err := InstallBrief(dir, "claude", hasStatus)
	must(t, err)
	var taken []string
	for _, h := range b.Taken {
		taken = append(taken, h.Event+": "+h.Calls)
	}
	want := []string{"Stop: satelle hook-v2 claude Stop", "PreToolUse: satelle hook gate --harness claude", "PreToolUse: satelle hook claude PreToolUse",
		"SessionStart: satelle hook-v2 claude SessionStart", "SessionStart: satelle brief", "SessionEnd: satelle hook end"}
	if !b.Changed || !slices.Equal(taken, want) {
		t.Errorf("it took away %q", taken)
	}
	made := read(t, dir, claudeFile)
	inside, starts := strings.CutPrefix(made, opening)
	inside, ends := strings.CutSuffix(inside, closing)
	if !starts || !ends {
		t.Fatalf("what is outside of hooks changed:\n%s", made)
	}
	hooks := `{"PreToolUse":[{"matcher":"Bash","hooks":[` + others[0] + `,` + others[1] + `]}],` +
		`"SessionStart":[{"hooks":[` + others[2] + `]},{"hooks":[` + briefHook + `]}],"SessionEnd":[{"hooks":[` + strings.Join(others[3:], ",") + `]}]}`
	if !sameJSON([]byte(inside), []byte(hooks)) || strings.Index(inside, "PreToolUse") > strings.Index(inside, "SessionStart") || !strings.Contains(inside, "7.50") {
		t.Errorf("the hooks are now\n%s", inside)
	}
	info, err := os.Stat(file)
	must(t, err)
	b, err = InstallBrief(dir, "claude", hasStatus)
	must(t, err)
	again, err := os.Stat(file)
	must(t, err)
	if b.Changed || !os.SameFile(info, again) || read(t, dir, claudeFile) != made {
		t.Errorf("run again it changes the file:\n%s", read(t, dir, claudeFile))
	}
	if notes := DeadHooks(dir, hasStatus); len(notes) != 0 {
		t.Errorf("it still names %q", notes)
	}
}

func TestOnlyWhatSatelleWroteInTheHooksOfAgyIsReplaced(t *testing.T) {
	t.Parallel()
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
	if notes := DeadHooks(dir, hasStatus); len(notes) != 1 || !strings.Contains(notes[0], agyFile+": the hook of SessionStart calls satelle hook gate") || !strings.Contains(notes[0], "satelle agy install brief") {
		t.Errorf("before it is installed the check names %q", notes)
	}
	b, err := InstallBrief(dir, "agy", hasStatus)
	must(t, err)
	if want := []Hook{{"SessionStart", "satelle hook gate"}, {"SessionStart", "satelle brief"}}; !b.Changed || !slices.Equal(b.Taken, want) {
		t.Errorf("it took away %q", b.Taken)
	}
	made := read(t, dir, agyFile)
	inside, starts := strings.CutPrefix(made, before)
	inside, ends := strings.CutSuffix(inside, after)
	if !starts || !ends {
		t.Fatalf("what is outside of the hook satelle changed:\n%s", made)
	}
	want := `{` + stop + `,"SessionStart":[` + status + `,` + own + `,{"type":"command","command":"satelle brief --hook agy","timeout":30}]}`
	if !sameJSON([]byte(inside), []byte(want)) || !strings.Contains(inside, "7.50") {
		t.Errorf("the hook satelle is now\n%s", inside)
	}
	info, err := os.Stat(file)
	must(t, err)
	b, err = InstallBrief(dir, "agy", hasStatus)
	must(t, err)
	again, err := os.Stat(file)
	must(t, err)
	if b.Changed || !os.SameFile(info, again) || read(t, dir, agyFile) != made {
		t.Errorf("run again it changes the file:\n%s", read(t, dir, agyFile))
	}
	if notes := DeadHooks(dir, hasStatus); len(notes) != 0 {
		t.Errorf("it still names %q", notes)
	}
}

func TestHarnessSettingsThatCannotBeReadAreLeft(t *testing.T) {
	t.Parallel()
	refused := func(program, dir, file, settings string) {
		t.Helper()
		_, err := InstallBrief(dir, program, hasStatus)
		holds(t, err, file)
		holds(t, err, "left as it is")
		if notes := DeadHooks(dir, hasStatus); len(notes) != 1 || !strings.Contains(notes[0], file) {
			t.Errorf("of %q the check says %q", settings, notes)
		}
		if now := read(t, filepath.Dir(file), filepath.Base(file)); now != settings {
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
		write(t, elsewhere, "{}")
		must(t, os.Remove(file))
		must(t, os.Symlink(elsewhere, file))
		refused(program, dir, file, "{}")
	}

	const off = `{"satelle": {"enabled": false, "SessionStart": [{"command": "satelle hook gate"}]}}`
	dir, file := checkoutOfAgy(t, off)
	_, err := InstallBrief(dir, "agy", hasStatus)
	holds(t, err, file+" is left as it is")
	holds(t, err, "switched off")
	if notes := DeadHooks(dir, hasStatus); len(notes) != 0 || read(t, dir, agyFile) != off {
		t.Errorf("of a hook that is switched off the check says %q, and the file is\n%s", notes, read(t, dir, agyFile))
	}

	outside := t.TempDir()
	dir, _ = checkout(t, "{}")
	must(t, os.Symlink(outside, filepath.Join(dir, ".grok")))
	_, err = InstallOwns(dir, "grok")
	holds(t, err, "left as it is")
	if exists(filepath.Join(outside, "hooks")) {
		t.Error("it wrote through a link to a place outside of the checkout")
	}

	dir, _ = checkout(t, "{}")
	work := filepath.Join(dir, folder, "runtime/work/sto_1")
	must(t, os.MkdirAll(work, 0o755))
	_, err = InstallBrief(work, "claude", hasStatus)
	holds(t, err, "is a work folder of the factory")
	if now := read(t, dir, claudeFile); now != "{}" {
		t.Errorf("from the work folder of another repository it wrote %q", now)
	}
}

func TestAnExtensionOfPiThatSatelleDidNotWriteIsLeft(t *testing.T) {
	t.Parallel()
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
			write(t, filepath.Join(dir, name), text)
		}
		return dir
	}
	stay := func(dir string, files map[string]string) {
		t.Helper()
		for name, text := range files {
			if now := read(t, dir, name); now != text {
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
			b, err := InstallBrief(dir, "pi", hasStatus)
			must(t, err)
			if b.Changed != changes || b.Path != filepath.Join(dir, brief) {
				t.Errorf("beside %q it did %+v", files, b)
			}
		}
		stay(dir, files)
	}
	ours := read(t, func() string {
		dir := with(nil)
		_, err := InstallBrief(dir, "pi", hasStatus)
		must(t, err)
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
		_, err := InstallBrief(dir, "pi", hasStatus)
		holds(t, err, c.says)
		holds(t, err, filepath.Join(dir, brief))
		stay(dir, c.files)
		if _, had := c.files[brief]; !had && exists(filepath.Join(dir, brief)) {
			t.Errorf("beside %q it wrote the file that pi would not load", c.files)
		}
		if notes := DeadHooks(dir, hasStatus); len(notes) != 0 {
			t.Errorf("beside %q the check says %q", c.files, notes)
		}
	}
	for _, inside := range []string{"", "extensions"} {
		dir, elsewhere := with(nil), t.TempDir()
		must(t, os.MkdirAll(filepath.Join(elsewhere, inside), 0o755))
		must(t, os.Symlink(elsewhere, filepath.Join(dir, ".pi")))
		_, err := InstallBrief(dir, "pi", hasStatus)
		holds(t, err, "is a link to a place outside of")
		if exists(filepath.Join(elsewhere, "extensions/satelle-brief.js")) {
			t.Error("it wrote through a link to a place outside of the checkout")
		}
	}
}

func TestABriefIsLackingOnlyForAProgramThatIsUsedOrFound(t *testing.T) {
	const (
		stands  = "#!/bin/sh\n"
		byHand  = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}]}}`
		dead    = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]}}`
		besides = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}],"SessionStart":[{"hooks":[` + briefHook + `]}]}}`
	)
	real, err := exec.LookPath("git")
	must(t, err)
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
			must(t, os.Symlink(real, filepath.Join(bin, "git")))
			t.Setenv("PATH", bin)
			dir, _ := checkout(t, c.settings)
			write(t, filepath.Join(dir, folder, configFile), "name = \"trial\"\n[session]\nskill = \"session\"\n")
			write(t, filepath.Join(dir, folder, agentsFile), c.agents)
			for at, there := range map[string]bool{filepath.Join(bin, "claude"): c.onPath, filepath.Join(dir, folder, "runtime/tools/bin/claude"): c.tool} {
				if there {
					write(t, at, stands)
					must(t, os.Chmod(at, 0o755))
				}
			}
			if c.linked {
				git(t, dir, "init", "--quiet")
				git(t, dir, "add", claudeFile, folder+"/"+configFile, folder+"/"+agentsFile)
				git(t, dir, "commit", "--quiet", "-m", "Start")
				linked := filepath.Join(t.TempDir(), "linked")
				git(t, dir, "worktree", "add", "--quiet", linked)
				dir = linked
			}
			var want []string
			if c.lacks {
				want = []string{filepath.Join(dir, claudeFile) + ": no hook gives a session of claude the brief: satelle claude install brief, run in that checkout, adds it"}
			}
			if notes := BriefLacks(dir); !slices.Equal(notes, want) {
				t.Errorf("it names %q", notes)
			}
		})
	}
}

func theirs(t *testing.T, all []Installed, err error, program string) Installed {
	t.Helper()
	must(t, err)
	at := slices.IndexFunc(all, func(i Installed) bool { return i.Program == program })
	if at < 0 {
		t.Fatalf("nothing is said of %s: %+v", program, all)
	}
	return all[at]
}

func TestAnEarlierFormOfEachHookIsReplacedAndWhatOthersWroteStays(t *testing.T) {
	t.Parallel()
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
	write(t, filepath.Join(dir, ".claude/settings.local.json"), local)
	git(t, dir, "init", "--quiet")
	all, err := InstallHooks(t.Context(), dir, hasStatus)
	did := theirs(t, all, err, "claude")
	must(t, did.Err)
	brief, owns := Hook{"SessionStart", "satelle brief"}, Hook{"PreToolUse", "satelle may-change"}
	if want := []Hook{{"SessionStart", "satelle hook-v2 claude SessionStart"}, brief, brief, owns, {"Stop", "satelle may-stop"}, owns, owns}; !did.Changed || !slices.Equal(did.Taken, want) {
		t.Errorf("it took away %+v", did.Taken)
	}
	made := read(t, dir, claudeFile)
	inside, starts := strings.CutPrefix(made, opening)
	inside, ends := strings.CutSuffix(inside, closing)
	want := `{"SessionStart":[{"hooks":[` + greets + `]},{"hooks":[` + briefHook + `]}],` +
		`"PreToolUse":[{"matcher":"Bash","hooks":[` + lint + `]},{"matcher":"Bash|Monitor","hooks":[` + among + `]},{"hooks":[` + prompts + `]},{"matcher":"Bash|Monitor","hooks":[` + ownsHook + `]}],` +
		`"Stop":[{"hooks":[` + lint + `]},{"hooks":[` + stopHook + `]}]}`
	if !starts || !ends || !sameJSON([]byte(inside), []byte(want)) || !strings.Contains(inside, "7.50") {
		t.Errorf("the settings are now\n%s", made)
	}
	if now := read(t, dir, ".claude/settings.local.json"); now != local {
		t.Errorf("the settings of this machine became\n%s", now)
	}
}

func TestEveryHookOfEveryProgramIsInstalledAndAFileThatCannotBeReadStopsNoOther(t *testing.T) {
	const third = `{"type":"command","command":"satelle status","timeout":9}`
	made := func(file string, more ...hook) *hooks {
		return &hooks{file: file, key: "hooks", each: slices.Concat(hooked["claude"].each, more), change: claudeHooks}
	}
	for name, use := range map[string]*hooks{
		"aaa-broken": made(".broken/settings.json"),
		"zzz-later":  made(".later/settings.json", hook{name: "third", event: "SessionEnd", handler: third, calls: []string{"status"}}),
	} {
		hooked[name] = use
		t.Cleanup(func() { delete(hooked, name) })
	}
	dir, _ := checkout(t, "{}")
	git(t, dir, "init", "--quiet")
	broken := filepath.Join(dir, ".broken/settings.json")
	write(t, broken, "{half")
	all, err := InstallHooks(t.Context(), dir, hasStatus)
	bad := theirs(t, all, err, "aaa-broken")
	holds(t, bad.Err, broken)
	holds(t, bad.Err, "left as it is")
	if bad.Changed || read(t, dir, ".broken/settings.json") != "{half" {
		t.Errorf("the file that cannot be read became %q", read(t, dir, ".broken/settings.json"))
	}
	both := `"SessionStart":[{"hooks":[` + briefHook + `]}],"PreToolUse":[{"matcher":"Bash|Monitor","hooks":[` + ownsHook + `]}],"Stop":[{"hooks":[` + stopHook + `]}]`
	for program, want := range map[string]struct {
		file, hooks string
		names       []string
	}{
		"claude":    {claudeFile, both, []string{"brief", "owns", "stop"}},
		"zzz-later": {".later/settings.json", both + `,"SessionEnd":[{"hooks":[` + third + `]}]`, []string{"brief", "owns", "stop", "third"}},
	} {
		did := theirs(t, all, err, program)
		must(t, did.Err)
		if !did.Changed || !slices.Equal(did.Hooks, want.names) || did.Path != filepath.Join(dir, want.file) {
			t.Errorf("of %s it says %+v", program, did)
		}
		if now := read(t, dir, want.file); !sameJSON([]byte(now), []byte(`{"hooks":{`+want.hooks+`}}`)) {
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
			home := atHome(t)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			outside, config := filepath.Join(home, "ignored"), filepath.Join(home, ".gitconfig")
			t.Setenv("GIT_CONFIG_GLOBAL", config)
			write(t, config, "[user]\n\tname = Tester\n\temail = tester@example.com\n[core]\n\texcludesFile = "+outside+"\n")
			top, err := filepath.EvalSymlinks(t.TempDir())
			must(t, err)
			git(t, top, "init", "--quiet")
			dir := filepath.Join(top, c.below)
			write(t, filepath.Join(dir, folder, configFile), "")
			if c.tracked {
				write(t, filepath.Join(dir, claudeFile), "{}")
				git(t, top, "add", "--all")
			}
			file := filepath.Join(top, c.file)
			if c.file == "OUTSIDE" {
				file = outside
			}
			write(t, file, c.text)
			for _, changes := range []bool{true, false} {
				all, err := InstallHooks(t.Context(), dir, hasStatus)
				did := theirs(t, all, err, "claude")
				must(t, did.Err)
				if did.Changed != changes {
					t.Fatalf("that it changed the file is %v", did.Changed)
				}
				if c.line == "" {
					if did.Ignored != nil {
						t.Errorf("it names %+v", *did.Ignored)
					}
					continue
				}
				if want := (Ignoring{file, c.line, c.says}); did.Ignored == nil || *did.Ignored != want {
					t.Errorf("it names %+v, and not %+v", did.Ignored, want)
				}
			}
		})
	}
}
