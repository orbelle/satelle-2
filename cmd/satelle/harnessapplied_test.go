package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4AnApplyCompletedBySatelleServeWritesNoStaleTrackedHarnessFile(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write(".satelle/.keep", "")
	if _, err := hook.Install(hook.InstallOptions{Root: repo, Home: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	harness := []string{hook.SettingsFile, hook.ManifestFile}
	git(append([]string{"add", "-f"}, harness...)...)
	git("commit", "-q", "-m", "blank harness")
	before := map[string][]byte{}
	for _, f := range harness {
		before[f], _ = os.ReadFile(filepath.Join(repo, f))
	}
	write(".satelle/satelle.toml", "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:me/demo.git\"\n[members.self.commands]\ntest = \"go test ./...\"\n")
	write(".satelle/workflows/delivery.toml", "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n")
	write(".satelle/agents.toml", "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"claude\", \"-p\", \"{prompt}\"]\n")
	git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows", ".satelle/agents.toml")
	git("commit", "-q", "-m", "policy")
	rev := git("rev-parse", "HEAD")

	var out bytes.Buffer
	harnessApplied(repo, rev, false, &out)
	if !strings.Contains(out.String(), "are stale") || strings.Contains(out.String(), "regenerated the claude harness rules") {
		t.Fatalf("AC4: the apply did not report the tracked harness stale: %s", out.String())
	}
	for _, f := range harness {
		if after, _ := os.ReadFile(filepath.Join(repo, f)); !bytes.Equal(before[f], after) {
			t.Fatalf("AC4: the apply wrote tracked %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".satelle", "runtime", "harness", rev, "claude-settings.json")); err != nil {
		t.Fatalf("AC4: the apply did not write the runtime launch settings: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".satelle", "runtime", "harness", rev, kernel.ClaudeOrchestratorFile)); err == nil {
		t.Fatal("the apply wrote orchestrator settings")
	}
}
