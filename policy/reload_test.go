package policy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// commitSatelleToml commits body as .satelle/satelle.toml in a new
// repository and returns the repository and the commit.
func commitSatelleToml(t *testing.T, body string) (repo, rev string) {
	t.Helper()
	repo = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "satelle.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".satelle/satelle.toml")
	run("commit", "-q", "-m", "policy")
	return repo, run("rev-parse", "HEAD")
}

// AC1, AC2, AC3: the effective [driver] reload of a policy loaded at a
// committed revision: unset is ["binary", "policy"] (the default), [] is
// empty (opted out), an explicit list is exactly that list. AC2: unset and
// [] stay distinct through policy.Load at a revision, through LoadFiles
// (the hub's copy of an uploaded policy), through a struct copy (the
// driver's settings) and through a JSON round trip.
func TestEffectiveReloadUnsetEmptyAndDeclared(t *testing.T) {
	const head = "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:demo.git\"\n"
	for _, c := range []struct {
		name, driver string
		declared     bool
		want         []string
		summary      string
	}{
		{"unset (AC1)", "", false, []string{"binary", "policy"}, "binary, policy (default)"},
		{"[driver] without reload (AC1)", "[driver]\nmax_parallel = 2\n", false, []string{"binary", "policy"}, "binary, policy (default)"},
		{"reload = [] (AC2)", "[driver]\nreload = []\n", true, []string{}, "none (declared)"},
		{"reload = [\"policy\"] (AC3)", "[driver]\nreload = [\"policy\"]\n", true, []string{"policy"}, "policy (declared)"},
		{"reload = [\"binary\"] (AC3)", "[driver]\nreload = [\"binary\"]\n", true, []string{"binary"}, "binary (declared)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo, rev := commitSatelleToml(t, head+c.driver)
			p, err := Load(repo, rev)
			if err != nil {
				t.Fatal(err)
			}
			files, sha, err := RevisionFiles(repo, rev)
			if err != nil {
				t.Fatal(err)
			}
			hubCopy, err := LoadFiles(files, sha)
			if err != nil {
				t.Fatal(err)
			}
			var viaJSON kernel.Driver
			data, err := json.Marshal(p.Driver)
			if err != nil || json.Unmarshal(data, &viaJSON) != nil {
				t.Fatalf("json round trip %s: %v", data, err)
			}
			settings := p.Driver // the driver keeps a copy of the applied [driver] table
			for where, d := range map[string]kernel.Driver{"Load": p.Driver, "LoadFiles": hubCopy.Driver, "copy": settings, "json": viaJSON} {
				if d.ReloadDeclared() != c.declared {
					t.Errorf("%s: declared %v, want %v (reload %#v)", where, d.ReloadDeclared(), c.declared, d.Reload)
				}
				if got := d.EffectiveReload(); !slices.Equal(got, c.want) {
					t.Errorf("%s: effective reload %q, want %q", where, got, c.want)
				}
				if got := d.ReloadSummary(); got != c.summary {
					t.Errorf("%s: summary %q, want %q", where, got, c.summary)
				}
				for _, trigger := range []string{kernel.ReloadBinary, kernel.ReloadPolicy} {
					if d.ReloadsOn(trigger) != slices.Contains(c.want, trigger) {
						t.Errorf("%s: ReloadsOn(%s) = %v with effective %q", where, trigger, d.ReloadsOn(trigger), c.want)
					}
				}
			}
			if ds := p.Diagnose(nil); ds.HasErrors() {
				t.Fatalf("diagnostics: %v", ds)
			}
		})
	}
}
