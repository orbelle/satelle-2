package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneCommandInstallsEveryHookAndASecondRunChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := filepath.Join(w.factory, ".claude/settings.json")
	files := map[string]string{
		"claude": file,
		"grok":   filepath.Join(w.factory, ".grok/hooks/satelle.json"),
		"agy":    filepath.Join(w.factory, ".agents/hooks.json"),
		"pi":     filepath.Join(w.factory, ".pi/extensions/satelle-owns.ts"),
	}
	brief := filepath.Join(w.factory, piFile)
	said := w.ok("install", "hooks")
	w.contains(said, "wrote "+brief+": it has the hooks of pi: brief\n")
	made, before := map[string]string{}, map[string]os.FileInfo{}
	for program, path := range files {
		hooks := "owns"
		switch program {
		case "claude":
			hooks = "brief, owns, stop"
		case "agy":
			hooks = "brief, owns"
		}
		w.contains(said, "wrote "+path+": it has the hooks of "+program+": "+hooks+"\n", "commit that file")
		data, err := os.ReadFile(path)
		w.must(err)
		made[path] = string(data)
		before[path], err = os.Stat(path)
		w.must(err)
		for _, own := range []string{w.factory, w.stage, filepath.Dir(w.program)} {
			if strings.Contains(made[path], own) {
				t.Errorf("%s holds %s of this machine:\n%s", path, own, data)
			}
		}
	}
	unchanged := func(args ...string) string {
		t.Helper()
		said := w.ok(args...)
		for program, path := range files {
			if args[0] == "install" || args[0] == program {
				w.contains(said, "nothing to change: "+path)
			}
			after, err := os.Stat(path)
			w.must(err)
			now, err := os.ReadFile(path)
			w.must(err)
			if !os.SameFile(before[path], after) || string(now) != made[path] || strings.Contains(said, "wrote") {
				t.Errorf("%v changed %s:\n%s\n%s", args, path, said, now)
			}
		}
		return said
	}
	unchanged("claude", "install", "brief")
	unchanged("agy", "install", "brief")
	w.contains(w.ok("pi", "install", "brief"), "nothing to change", brief)
	for program := range files {
		unchanged(program, "install", "owns")
	}
	w.contains(unchanged("install", "hooks"), "nothing to change: "+brief)
	if said := unchanged("install", "hooks"); strings.Contains(said, "git ignores") {
		t.Errorf("of a file that git does not ignore it says\n%s", said)
	}
	ignores := filepath.Join(w.factory, ".gitignore")
	w.write(ignores, "/bin/\n.claude/\n")
	w.contains(unchanged("install", "hooks"), "git ignores "+file, "line 2 of "+ignores+" is .claude/\n")
	if _, err := os.Lstat(filepath.Join(w.factory, ".claude/settings.local.json")); !os.IsNotExist(err) {
		t.Errorf("the settings of this machine alone are there: %v", err)
	}
}

func TestAFileOfHooksThatLeadsOutIsNamedAndTheCommandFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file, elsewhere := filepath.Join(w.factory, ".claude/settings.json"), filepath.Join(w.stage, "settings.json")
	w.write(elsewhere, "{}")
	w.must(os.Mkdir(filepath.Dir(file), 0o755))
	w.must(os.Symlink(elsewhere, file))
	w.refused(file+" is a link to a place outside of "+w.factory, "install", "hooks")
	if now := w.read("settings.json"); now != "{}" {
		t.Errorf("the file outside became %q", now)
	}
}
