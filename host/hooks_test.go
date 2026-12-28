package host

import (
	"os"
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

	dir, _ = checkout(t, "{}")
	work := filepath.Join(dir, folder, "runtime/work/sto_1")
	must(t, os.MkdirAll(work, 0o755))
	_, err := InstallBrief(work, "claude", hasStatus)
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
