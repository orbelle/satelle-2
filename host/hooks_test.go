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

func deadHooks(dir string) []string {
	return slices.DeleteFunc(HookNotes(dir, hasStatus), func(note string) bool { return !strings.Contains(note, "this program does not have") })
}

func noteOf(dir, program, file, hook, how string) string {
	return filepath.Join(dir, file) + ": the hook " + hook + " of " + program + " is " + how + ": satelle install hooks, run in that checkout, puts it there"
}

func uses(program string) string {
	return "[agents.coder]\nprogram = \"" + program + "\"\nmodel = \"m\"\nfamily = \"f\"\nlimit = \"1h\"\n"
}

func onlyGit(t *testing.T) (bin string) {
	t.Helper()
	real, err := exec.LookPath("git")
	must(t, err)
	bin = t.TempDir()
	must(t, os.Symlink(real, filepath.Join(bin, "git")))
	t.Setenv("PATH", bin)
	return bin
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
	if notes := deadHooks(dir); len(notes) != 0 {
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
	if notes := deadHooks(dir); len(notes) != 1 || !strings.Contains(notes[0], agyFile+": the hook of SessionStart calls satelle hook gate") || !strings.Contains(notes[0], "satelle install hooks") {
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
	if notes := deadHooks(dir); len(notes) != 0 {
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
		if notes := deadHooks(dir); len(notes) != 1 || !strings.Contains(notes[0], file) {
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
	if notes := deadHooks(dir); len(notes) != 0 || read(t, dir, agyFile) != off {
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
		if notes := deadHooks(dir); len(notes) != 0 {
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

func TestAHookIsMissingOrOldOnlyForAProgramThatIsUsedOrFound(t *testing.T) {
	const (
		stands  = "#!/bin/sh\n"
		byHand  = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}]}}`
		dead    = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]}}`
		earlier = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + ownsHook + `]}]}}`
		besides = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}],"SessionStart":[{"hooks":[` + briefHook + `]}]}}`
	)
	type named struct{ hook, how string }
	all := []named{{"brief", "missing"}, {"owns", "missing"}, {"stop", "missing"}}
	for _, c := range []struct {
		name, settings, agents string
		onPath, tool, linked   bool
		lacks                  []named
		dead                   string
	}{
		{name: "used", settings: "{}", agents: uses("claude"), lacks: all},
		{name: "on the PATH", settings: "{}", onPath: true, lacks: all},
		{name: "a tool of the factory", settings: "{}", tool: true, lacks: all},
		{name: "a tool of the factory, seen from a worktree", settings: "{}", tool: true, linked: true, lacks: all},
		{name: "only a dead hook", settings: dead, onPath: true, lacks: all, dead: "SessionStart"},
		{name: "neither used nor found", settings: "{}"},
		{name: "a dead hook of one that is neither used nor found", settings: dead, dead: "SessionStart"},
		{name: "only another program is used", settings: "{}", agents: uses("codex")},
		{name: "a brief written by hand", settings: byHand, onPath: true, lacks: []named{{"brief", "old"}, all[1], all[2]}},
		{name: "a brief beside a dead hook", settings: besides, onPath: true, lacks: all[1:], dead: "Stop"},
		{name: "an earlier form of another hook", settings: earlier, onPath: true, lacks: []named{all[0], {"owns", "old"}, all[2]}},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := onlyGit(t)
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
			if c.dead != "" {
				want = append(want, filepath.Join(dir, claudeFile)+": the hook of "+c.dead+" calls satelle hook gate, which this program does not have: satelle install hooks, run in that checkout, takes it away")
			}
			for _, n := range c.lacks {
				want = append(want, noteOf(dir, "claude", claudeFile, n.hook, n.how))
			}
			if notes := HookNotes(dir, hasStatus); !slices.Equal(notes, want) {
				t.Errorf("it names %q", notes)
			}
		})
	}
}

func TestEachHookFileIsNamedWithWhatMendsIt(t *testing.T) {
	const (
		grokFile = ".grok/hooks/satelle.json"
		piOwns   = ".pi/extensions/satelle-owns.ts"
		piBriefs = ".pi/extensions/satelle-brief.js"
		off      = `"satelle":{"enabled":false,"SessionStart":[{"command":"satelle brief"}]}`
		gate     = `"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]`
		oldOwns  = `"PreToolUse":[{"matcher":"Bash","hooks":[` + ownsHook + `]}]`
		byItself = ": satelle agy install owns, run in that checkout, puts it there"
		replaced = "satelle install hooks, run in that checkout, takes it away"
		moved    = "satelle install hooks leaves it as it is: move it away, and then run that command"
	)
	for _, c := range []struct {
		name, program string
		files         map[string]string
		want          [][]string
	}{
		{"nothing for agy", "agy", nil, [][]string{{agyFile, "hook brief of agy is missing: satelle install hooks"}, {agyFile, "hook owns of agy is missing: satelle install hooks"}}},
		{"both of agy old", "agy", map[string]string{agyFile: `{"satelle":{"SessionStart":[{"command":"satelle brief"}]},"satelle-owns":{` + oldOwns + `}}`},
			[][]string{{agyFile, "hook brief of agy is old: satelle install hooks"}, {agyFile, "hook owns of agy is old: satelle install hooks"}}},
		{"the brief of agy switched off", "agy", map[string]string{agyFile: `{` + off + `}`}, [][]string{{"hook owns of agy is missing" + byItself}}},
		{"the brief of agy switched off and owns old", "agy", map[string]string{agyFile: `{` + off + `,"satelle-owns":{` + oldOwns + `}}`}, [][]string{{"hook owns of agy is old" + byItself}}},
		{"a dead call beside a brief that is switched off", "", map[string]string{agyFile: `{` + off + `,"satelle-owns":{` + gate + `}}`}, [][]string{{agyFile, "calls satelle hook gate", "take it out by hand"}}},
		{"a dead call under satelle-owns", "", map[string]string{agyFile: `{"satelle-owns":{` + gate + `}}`}, [][]string{{agyFile, "calls satelle hook gate", replaced}}},
		{"owns of agy switched off", "agy", map[string]string{agyFile: `{"satelle-owns":{"enabled":false}}`}, [][]string{{agyFile, "it was not checked", "enabled is no list"}}},
		{"a brief switched off beside owns that cannot be read", "agy", map[string]string{agyFile: `{` + off + `,"satelle-owns":{"enabled":false}}`}, [][]string{{agyFile, "it was not checked", "enabled is no list"}}},
		{"nothing for grok", "grok", nil, [][]string{{grokFile, "hook owns of grok is missing: satelle install hooks"}}},
		{"a dead call of grok", "", map[string]string{grokFile: `{"hooks":{` + gate + `}}`}, [][]string{{grokFile, "calls satelle hook gate", replaced}}},
		{"a file of grok that cannot be read", "grok", map[string]string{grokFile: `{half`}, [][]string{{grokFile, "it was not checked", "is not plain JSON"}}},
		{"nothing for pi", "pi", nil, [][]string{{piOwns, "hook owns of pi is missing: satelle install hooks"}, {piBriefs, "hook brief of pi is missing: satelle install hooks"}}},
		{"another text for pi", "pi", map[string]string{piOwns: piExtension, piBriefs: piBrief + "// mine"}, [][]string{{piBriefs, "hook brief of pi may be old", moved}}},
		{"another text for pi, which is neither used nor found", "", map[string]string{piOwns: "mine", piBriefs: "mine"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			onlyGit(t)
			dir := t.TempDir()
			write(t, filepath.Join(dir, folder, configFile), "name = \"trial\"\n")
			if c.program != "" {
				tool := filepath.Join(dir, folder, "runtime/tools/bin", c.program)
				write(t, tool, "#!/bin/sh\n")
				must(t, os.Chmod(tool, 0o755))
			}
			for name, text := range c.files {
				write(t, filepath.Join(dir, name), text)
			}
			notes := HookNotes(dir, hasStatus)
			if len(notes) != len(c.want) {
				t.Fatalf("it names %q", notes)
			}
			for i, parts := range c.want {
				for _, part := range parts {
					if !strings.Contains(notes[i], part) {
						t.Errorf("%q does not say %q", notes[i], part)
					}
				}
			}
			if len(notes) != 1 || !strings.Contains(notes[0], byItself) {
				return
			}
			_, err := InstallOwns(dir, "agy")
			must(t, err)
			if now := read(t, dir, agyFile); !strings.Contains(now, off) || !strings.Contains(now, "satelle may-change") {
				t.Errorf("the file is now\n%s", now)
			}
			if notes := HookNotes(dir, hasStatus); len(notes) != 0 {
				t.Errorf("after the command it still names %q", notes)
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
	onlyGit(t)
	tool := filepath.Join(dir, folder, "runtime/tools/bin/zzz-later")
	write(t, tool, "#!/bin/sh\n")
	must(t, os.Chmod(tool, 0o755))
	named := func(when string, want ...string) {
		t.Helper()
		var found []string
		for _, f := range Doctor(t.Context(), dir, "", false, hasStatus) {
			if f.What == "hooks" && f.Works {
				found = append(found, f.Note)
			}
		}
		notes := HookNotes(dir, hasStatus)
		if len(notes) == 0 || !strings.Contains(notes[0], broken+": it was not checked") || !slices.Equal(notes[1:], want) || !slices.Equal(found, notes) {
			t.Errorf("%s check names %q, and doctor %q", when, notes, found)
		}
	}
	var missing []string
	for _, name := range []string{"brief", "owns", "stop", "third"} {
		missing = append(missing, noteOf(dir, "zzz-later", ".later/settings.json", name, "missing"))
	}
	named("before they are installed", missing...)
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
	named("after they were installed")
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
