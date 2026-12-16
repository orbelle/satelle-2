package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

// G29: generated grants, actual installed reach and arbitrary probes are
// repository-local. No live model or forge is involved.
func TestDoctorAppliedAutoMode(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	for i, command := range []string{"gh pr create", "make preview"} {
		repo := testutil.TempDir(t)
		git(t, repo, "init", "-q", "-b", "main")
		c.expect(0, repo, "init")
		if got := c.expect(0, repo, "doctor"); !strings.Contains(got, "No applied policy") {
			t.Fatal(got)
		}
		c.expect(0, repo, "install", "--harness", "claude")
		cfg := filepath.Join(repo, ".satelle", "satelle.toml")
		writeFile(t, cfg, "name='sample'\n[members.self.commands]\nshow='"+command+"'\nunused='curl'\n")
		writeFile(t, filepath.Join(repo, ".satelle", "workflows", "work.toml"), `name="work"
kind="story"
prefix="sto"
version=1
start="preview"
[stations]
preview={commands=["show"],next="end"}
end={terminal=true}
`)
		rev := commit(t, repo, "permissions")
		c.expect(0, repo, "policy", "apply", rev)
		writeFile(t, cfg, "name='edited'\n[members.self.commands]\nshow='curl'\n")
		commit(t, repo, "unapplied change")
		out := c.expect(0, repo, "doctor", "--command", "curl", "--command", "git push --force origin story/a")
		for _, want := range []string{"drift:", rev, "work/preview show argv=\"" + command + "\" would-allow: Bash(" + command + ")", "argv=\"curl\" would-prompt", "blocked: Bash(git push --force*)", "outside Satelle", "sha256:", "autoMode not visible", "claude --settings"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %q in %s", want, out)
			}
		}
		if strings.Contains(out, "stale") {
			t.Fatal(out)
		}
		if i == 1 {
			for _, path := range []string{".claude/settings.json", ".satelle/harness/claude.manifest", ".satelle/runtime/harness/" + rev + "/claude-settings.json"} {
				b, err := os.ReadFile(filepath.Join(repo, path))
				if err != nil || strings.Contains(string(b), "gh pr create") || strings.Contains(out, "gh pr create") {
					t.Fatalf("%s: %v: %s", path, err, b)
				}
			}
		}
	}
}
