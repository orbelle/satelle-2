package host

import (
	"os"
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

	dir, _ = checkout(t, "{}")
	work := filepath.Join(dir, folder, "runtime/work/sto_1")
	must(t, os.MkdirAll(work, 0o755))
	_, err = InstallBrief(work, "claude", hasStatus)
	holds(t, err, "is a work folder of the factory")
	if now := read(t, dir, claudeFile); now != "{}" {
		t.Errorf("from the work folder of another repository it wrote %q", now)
	}
}
