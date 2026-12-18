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
		writeFile(t, cfg, "name='sample'\n[members.self.commands]\nshow='"+command+"'\nunused='curl'\n[orchestrator]\nharness='claude'\n")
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
		if applied := c.expect(0, repo, "policy", "apply", rev); !strings.Contains(applied, "are stale") {
			t.Fatalf("the first apply must report the committed blank harness stale: %s", applied)
		}
		c.expect(0, repo, "install", "--harness", "claude")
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

// sto_10b5dbf6 AC6: satelle doctor and satelle status in a control checkout
// with an applied policy print the effective [driver] reload and whether it
// is the default or declared; doctor warns when binary is not in it.
func TestDoctorAndStatusPrintTheEffectiveReload(t *testing.T) {
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	cfg := filepath.Join(repo, ".satelle", "satelle.toml")
	const warning = "satelle serve keeps running its old build after its executable is rebuilt or updated"
	for _, tc := range []struct {
		driver, want string
		warns        bool
	}{
		{"", "reload: binary, policy (default)", false},
		{"[driver]\nreload = [\"policy\"]\n", "reload: policy (declared)", true},
		{"[driver]\nreload = []\n", "reload: none (declared)", true},
		{"[driver]\nreload = [\"binary\"]\n", "reload: binary (declared)", false},
	} {
		writeFile(t, cfg, "name='sample'\nmode='observe'\n"+tc.driver)
		rev := commit(t, repo, "reload "+tc.want)
		c.expect(0, repo, "policy", "apply", rev)
		doctor := c.expect(0, repo, "doctor")
		if !strings.Contains(doctor, tc.want+"\n") || strings.Contains(doctor, warning) != tc.warns {
			t.Fatalf("doctor under %q, want %q (warning %v):\n%s", tc.driver, tc.want, tc.warns, doctor)
		}
		if status := c.expect(0, repo, "status"); !strings.Contains(status, tc.want+"\n") {
			t.Fatalf("status under %q, want %q:\n%s", tc.driver, tc.want, status)
		}
	}
}

func TestAC4DoctorSaysALocalFileHubIsNotEnforced(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	out := c.expect(0, repo, "doctor")
	if !strings.Contains(out, "transitions attributable, not enforced: the ledger is writable by the agents' OS user") || strings.Contains(out, "transitions enforced") {
		t.Fatalf("AC4: doctor on a local file hub:\n%s", out)
	}
}
