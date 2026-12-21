package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestGlobalCLIAndProjectConfiguration(t *testing.T) {
	clearSatelleEnv(t)
	bin := testutil.TempDir(t)
	buildSatelle(t, testutil.Executable(bin, "satelle"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := testutil.TempDir(t)
	write := func(path, text string) {
		t.Helper()
		if err := writeLocked(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, ok bool, input, command string, args ...string) string {
		t.Helper()
		cmd := fixtureCommand(t, command, args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("%s %v in %s: want success=%v: %v %s", command, args, dir, ok, err, out)
		}
		return string(out)
	}
	run(root, true, "", "git", "init", "-q")
	sub := filepath.Join(root, "src", "library")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	run(sub, false, "", "satelle", "report")
	run(root, true, "", "satelle", "init")
	run(sub, false, "", "satelle", "init")
	if got := run(sub, true, "", "satelle", "report"); strings.TrimSpace(got) != `{"Blank":true,"Sequence":3}` {
		t.Fatal(got)
	}
	project := filepath.Join(root, ".satelle")
	write(filepath.Join(project, "site.local.toml"), "private")
	write(filepath.Join(project, ".env"), "private")
	if got := run(root, true, "", "git", "ls-files", "--others", "--exclude-standard"); got != ".satelle/.gitignore\n.satelle/satelle.toml\n" {
		t.Fatalf("expected only shared configuration in Git: %s", got)
	}

	run(sub, true, "", "git", "init", "-q")
	run(sub, false, "", "satelle", "report")
	run(sub, true, "", "satelle", "init")
	if got := run(sub, true, "", "satelle", "report"); !strings.Contains(got, `"Blank":true`) {
		t.Fatal(got)
	}
	if got := run(sub, true, "", "satelle", "-dir", filepath.Join(project, "runtime"), "report"); strings.TrimSpace(got) != `{"Blank":true,"Sequence":3}` {
		t.Fatal(got)
	}
}
