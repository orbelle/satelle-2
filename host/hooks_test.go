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
		`{"type":"command","command":"[ -n \"$GROK_HOOK_EVENT\" ] || satelle hook gate"}`,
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

func TestInstallingForGrokReplacesOnlyWhatSatelleWrote(t *testing.T) {
	t.Parallel()
	const (
		before = "# Ours\r\n\n  Use tabs.  \n"
		older  = "# The brief of Satelle\n\nRun something else.\n\nThis is the end of what `satelle grok install brief` wrote.\n"
		after  = "\n# The brief of Satelle, as we see it\n\tno newline at the end"
	)
	settings := func(hook string) string {
		return `{"PreToolUse":[{"matcher":"Bash","hooks":[` + oldHook("hook", "PreToolUse") + `]}],
		"SessionStart":[{"hooks":[{"type":"command","command":"satelle brief","timeout":7.50},` + hook + `]},{"matcher":"startup","hooks":[{"type":"command","command":"./hello"}]}]}`
	}
	dir, file := checkout(t, opening+settings(earlierBriefHook)+closing)
	path := filepath.Join(dir, grok.rule.file)
	write(t, path, before+older+after+"\n"+older)
	b, err := InstallBrief(dir, "grok", hasStatus)
	must(t, err)
	if !b.Changed || b.Path != path || b.Mended != file || len(b.Taken) != 0 {
		t.Errorf("it says %+v", b)
	}
	if now := read(t, dir, grok.rule.file); now != before+grokRule+after+"\n" {
		t.Errorf("the instructions are now\n%s", now)
	}
	made := read(t, dir, claudeFile)
	inside, starts := strings.CutPrefix(made, opening)
	inside, ends := strings.CutSuffix(inside, closing)
	if !starts || !ends || !sameJSON([]byte(inside), []byte(settings(briefHook))) || !strings.Contains(inside, "7.50") {
		t.Errorf("the settings for claude are now\n%s", made)
	}
	var was []os.FileInfo
	for _, at := range []string{path, file} {
		info, err := os.Stat(at)
		must(t, err)
		was = append(was, info)
	}
	b, err = InstallBrief(dir, "grok", hasStatus)
	must(t, err)
	for i, at := range []string{path, file} {
		if now, err := os.Stat(at); err != nil || b.Changed || b.Mended != "" || !os.SameFile(was[i], now) {
			t.Errorf("run again it writes %s: %v, %+v", at, err, b)
		}
	}

	dir, file = checkout(t, "")
	must(t, os.Remove(file))
	write(t, filepath.Join(dir, grok.rule.file), after)
	b, err = InstallBrief(dir, "grok", hasStatus)
	must(t, err)
	if now := read(t, dir, grok.rule.file); now != after+"\n\n"+grokRule {
		t.Errorf("without a block before, the instructions are now\n%s", now)
	}
	if b.Mended != "" || exists(file) {
		t.Errorf("without settings for claude it made them: %+v", b)
	}
}

func TestHarnessSettingsThatCannotBeReadAreLeft(t *testing.T) {
	t.Parallel()
	refused := func(dir, file, settings string) {
		t.Helper()
		_, err := InstallBrief(dir, "claude", hasStatus)
		holds(t, err, file)
		holds(t, err, "left as it is")
		if notes := DeadHooks(dir, hasStatus); len(notes) != 1 || !strings.Contains(notes[0], file) {
			t.Errorf("of %q the check says %q", settings, notes)
		}
		if now := read(t, dir, claudeFile); now != settings {
			t.Errorf("%q became %q", settings, now)
		}
	}
	for _, settings := range []string{`{"hooks": {`, `[]`, ``, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`, `{"hooks": {"Stop": [{"matcher": "x"}]}}`, `{"hooks": {"Stop": [{"hooks": ["satelle hook"]}]}}`} {
		dir, file := checkout(t, settings)
		refused(dir, file, settings)
	}
	dir, file := checkout(t, "")
	elsewhere := filepath.Join(t.TempDir(), "settings.json")
	write(t, elsewhere, "{}")
	must(t, os.Remove(file))
	must(t, os.Symlink(elsewhere, file))
	refused(dir, file, "{}")

	left := func(dir, names string) {
		t.Helper()
		_, err := InstallBrief(dir, "grok", hasStatus)
		holds(t, err, names)
		holds(t, err, "left as it is")
	}
	const endless = "# The brief of Satelle\n\nOur own words.\n"
	dir, _ = checkout(t, "{}")
	file = filepath.Join(dir, grok.rule.file)
	write(t, file, endless)
	left(dir, file)
	if now := read(t, dir, grok.rule.file); now != endless {
		t.Errorf("a block without its end became %q", now)
	}
	must(t, os.Remove(file))
	elsewhere = filepath.Join(t.TempDir(), "satelle.md")
	write(t, elsewhere, "Theirs\n")
	must(t, os.Symlink(elsewhere, file))
	left(dir, file)
	if now := read(t, filepath.Dir(elsewhere), "satelle.md"); now != "Theirs\n" {
		t.Errorf("through a link it wrote %q", now)
	}

	dir, _ = checkout(t, "{}")
	outside := t.TempDir()
	must(t, os.Symlink(outside, filepath.Join(dir, ".grok")))
	left(dir, filepath.Join(dir, ".grok"))
	if exists(filepath.Join(outside, "rules")) {
		t.Error("through a linked folder it wrote outside of the checkout")
	}

	dir, file = checkout(t, `{"hooks": []}`)
	left(dir, file)
	if exists(filepath.Join(dir, ".grok")) {
		t.Error("beside settings that cannot be read it wrote the instructions")
	}

	dir, _ = checkout(t, "{}")
	work := filepath.Join(dir, folder, "runtime/work/sto_1")
	must(t, os.MkdirAll(work, 0o755))
	_, err := InstallBrief(work, "claude", hasStatus)
	holds(t, err, "is a work folder of the factory")
	if now := read(t, dir, claudeFile); now != "{}" {
		t.Errorf("from the work folder of another repository it wrote %q", now)
	}
}

func TestABriefIsLackingOnlyForAProgramThatIsUsedOrFound(t *testing.T) {
	const (
		stands = "#!/bin/sh\n"
		byHand = `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"satelle brief"}]}]}}`
		dead   = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]}}`
	)
	besides := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}],"SessionStart":[{"hooks":[` + briefHook + `]}]}}`
	real, err := exec.LookPath("git")
	must(t, err)
	uses := func(program string) string {
		return "[agents.coder]\nprogram = \"" + program + "\"\nmodel = \"m\"\nfamily = \"f\"\nlimit = \"1h\"\n"
	}
	for _, c := range []struct {
		name, settings, agents string
		onPath, tool, linked   bool
		lacks                  bool
		lacksRule              bool
		rule                   string
	}{
		{name: "used", settings: "{}", agents: uses("claude"), lacks: true},
		{name: "on the PATH", settings: "{}", onPath: true, lacks: true},
		{name: "a tool of the factory", settings: "{}", tool: true, lacks: true},
		{name: "a tool of the factory, seen from a worktree", settings: "{}", tool: true, linked: true, lacks: true},
		{name: "only a dead hook", settings: dead, onPath: true, lacks: true},
		{name: "neither used nor found", settings: "{}"},
		{name: "only grok is used", settings: "{}", agents: uses("grok"), lacksRule: true},
		{name: "grok has only instructions of others", settings: "{}", agents: uses("grok"), rule: "Use tabs.\n", lacksRule: true},
		{name: "grok has its instructions", settings: "{}", agents: uses("grok"), rule: grokRule},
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
			if c.rule != "" {
				write(t, filepath.Join(dir, grok.rule.file), c.rule)
			}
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
			if c.lacksRule {
				want = []string{filepath.Join(dir, grok.rule.file) + ": nothing there tells a session of grok to run satelle brief: satelle grok install brief, run in that checkout, adds it"}
			}
			if notes := BriefLacks(dir); !slices.Equal(notes, want) {
				t.Errorf("it names %q", notes)
			}
		})
	}
}
