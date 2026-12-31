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
	w.contains(w.ok("install", "hooks"), "wrote "+file+": it has the hooks of claude: brief, owns\n", "commit that file")
	made, err := os.ReadFile(file)
	w.must(err)
	for _, own := range []string{w.factory, w.stage, filepath.Dir(w.program)} {
		if strings.Contains(string(made), own) {
			t.Errorf("the file holds %s of this machine:\n%s", own, made)
		}
	}
	before, err := os.Stat(file)
	w.must(err)
	unchanged := func(args ...string) string {
		t.Helper()
		said := w.ok(args...)
		w.contains(said, "nothing to change: "+file)
		after, err := os.Stat(file)
		w.must(err)
		now, err := os.ReadFile(file)
		w.must(err)
		if !os.SameFile(before, after) || string(now) != string(made) || strings.Contains(said, "wrote") {
			t.Errorf("%v changed the file:\n%s\n%s", args, said, now)
		}
		return said
	}
	unchanged("claude", "install", "brief")
	unchanged("claude", "install", "owns")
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
