package gate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/policy"
)

const wiringFlow = "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"

func wiringGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func wiringWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wiringRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	wiringGit(t, dir, "init", "-q", "-b", "main")
	wiringWrite(t, dir, "README.md", "demo\n")
	wiringGit(t, dir, "add", "README.md")
	wiringGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func commitGeneratedHarness(t *testing.T, dir, commands string) string {
	t.Helper()
	wiringWrite(t, dir, ".satelle/satelle.toml", "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:me/demo.git\"\n[members.self.commands]\n"+commands)
	wiringWrite(t, dir, ".satelle/workflows/delivery.toml", wiringFlow)
	wiringGit(t, dir, "add", "-f", ".satelle")
	wiringGit(t, dir, "commit", "-q", "-m", "policy")
	p, err := policy.Load(dir, wiringGit(t, dir, "rev-parse", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := os.ReadFile(filepath.Join(dir, hook.SettingsFile))
	manifest, _ := os.ReadFile(filepath.Join(dir, hook.ManifestFile))
	g, err := hook.Render(settings, manifest, p)
	if err != nil {
		t.Fatal(err)
	}
	wiringWrite(t, dir, hook.SettingsFile, string(g.Settings))
	wiringWrite(t, dir, hook.ManifestFile, string(g.Manifest))
	wiringGit(t, dir, "add", "-f", hook.SettingsFile, hook.ManifestFile)
	wiringGit(t, dir, "commit", "-q", "-m", "harness")
	return wiringGit(t, dir, "rev-parse", "HEAD")
}

func TestAC1AC2GeneratedHarnessPassesReviewWiringOnlyInTheControlRepository(t *testing.T) {
	ctx := context.Background()
	control := wiringRepo(t)
	applied := commitGeneratedHarness(t, control, "test = \"go test ./...\"\n")
	forged := "test = \"go test -race ./...\"\n"

	wiringGit(t, control, "checkout", "-q", "-b", "story/process")
	candidate := commitGeneratedHarness(t, control, forged)
	if err := VerifyReviewWiring(ctx, control, applied, control, candidate); err != nil {
		t.Fatalf("AC1: a control candidate's generated harness was refused: %v", err)
	}

	member := wiringRepo(t)
	revision := commitGeneratedHarness(t, member, forged)
	err := VerifyReviewWiring(ctx, control, applied, member, revision)
	if err == nil || !strings.Contains(err.Error(), hook.SettingsFile) {
		t.Fatalf("AC2: a member candidate's harness generated from its own .satelle policy was let through: %v", err)
	}
}
