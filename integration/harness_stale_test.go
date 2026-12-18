package integration

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const staleHarnessFlow = "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"

func writePolicy(t *testing.T, c *claudeRepo, origin string) {
	t.Helper()
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"" + origin + "\"\n[members.self.commands]\ntest = \"go test ./...\"\n" +
		"[members.app]\norigin = \"git@example.com:me/app.git\"\n[members.app.commands]\ntest = \"npm test\"\n"
	agents := "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"claude\", \"-p\", \"{prompt}\"]\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": staleHarnessFlow, ".satelle/agents.toml": agents} {
		writeFile(t, filepath.Join(c.root, p), body)
	}
}

func TestAC4FirstApplyWritesNoTrackedHarnessFileAndNamesTheProcessStoryRoute(t *testing.T) {
	c := newClaudeRepo(t)
	harness := []string{".claude/settings.json", ".satelle/harness/claude.manifest"}
	c.satelle(nil, "install", "--harness", "claude")
	c.git(append([]string{"add", "-f"}, harness...)...)
	c.git("commit", "-q", "-m", "blank harness")
	before := map[string][]byte{}
	for _, f := range harness {
		before[f] = []byte(readText(t, filepath.Join(c.root, f)))
	}
	writePolicy(t, c, "git@example.com:me/demo.git")
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows", ".satelle/agents.toml")
	c.git("commit", "-q", "-m", "policy")
	rev := c.git("rev-parse", "HEAD")
	out := c.satelle(nil, "policy", "apply", "main")
	if !strings.Contains(out, "applied policy "+rev) {
		t.Fatalf("AC4: apply: %s", out)
	}
	for _, want := range []string{"are stale", harness[0], harness[1], "nothing was written to tracked files", "process story", "run satelle install --harness claude and commit"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC4: apply does not report %q: %s", want, out)
		}
	}
	if strings.Contains(out, "regenerated the claude harness rules") {
		t.Fatalf("AC4: apply regenerated tracked files: %s", out)
	}
	if st := c.git(append([]string{"status", "--porcelain", "--"}, harness...)...); st != "" {
		t.Fatalf("AC4: apply left tracked harness files modified:\n%s", st)
	}
	for _, f := range harness {
		if !bytes.Equal(before[f], []byte(readText(t, filepath.Join(c.root, f)))) {
			t.Fatalf("AC4: apply wrote %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(c.root, ".satelle", "runtime", "harness", rev, "claude-settings.json")); err != nil {
		t.Fatalf("AC4: apply must still write the ignored launch settings: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.root, ".satelle", "runtime", "harness", rev, "claude-orchestrator.json")); err != nil {
		t.Fatalf("AC4: apply must write the orchestrator settings of the applied revision: %v", err)
	}
	if !strings.Contains(out, "wrote the orchestrator settings") {
		t.Fatalf("AC4: apply does not say it wrote the orchestrator settings: %s", out)
	}
}

func TestAC5TrackedHarnessFilesAreByteIdenticalOnTwoHosts(t *testing.T) {
	harness := []string{".claude/settings.json", ".satelle/harness/claude.manifest"}
	var files [][]string
	for _, remote := range []string{"git@example.com:me/demo.git", "https://example.com/me/demo.git"} {
		c := newClaudeRepo(t)
		pinned := testutil.Executable(testutil.TempDir(t), "satelle-2")
		buildSatelle(t, pinned)
		writePolicy(t, c, "git@example.com:me/demo.git")
		c.git("remote", "add", "origin", remote)
		c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows", ".satelle/agents.toml")
		c.git("commit", "-q", "-m", "policy")
		c.satelle(nil, "policy", "apply", "main")
		c.satelle(nil, "install", "--harness", "claude", "--binary", pinned)
		doctor := exec.Command(c.bin, "doctor")
		doctor.Dir, doctor.Env = c.root, commandEnv(t, gitEnv(filepath.Dir(c.root))...)
		report, _ := doctor.CombinedOutput()
		for _, stale := range []string{"stale or missing inline autoMode settings", "stale or missing manifest", "stale allow"} {
			if strings.Contains(string(report), stale) {
				t.Fatalf("AC5: doctor on a host with remote %s reports %q right after install:\n%s", remote, stale, report)
			}
		}
		var got []string
		for _, f := range harness {
			body := readText(t, filepath.Join(c.root, f))
			if strings.Contains(body, c.root) || strings.Contains(body, pinned) || strings.Contains(body, remote) {
				t.Fatalf("AC5: tracked %s names a host path or remote: %s", f, body)
			}
			got = append(got, body)
		}
		pin := filepath.Join(".satelle", "runtime", "hook-binary")
		if !strings.Contains(readText(t, filepath.Join(c.root, pin)), pinned) {
			t.Fatal("AC5: the pin does not hold this host's install path")
		}
		if ignored := c.git("check-ignore", pin); ignored != pin {
			t.Fatalf("AC5: the host path is in a file Git does not ignore: %q", ignored)
		}
		files = append(files, got)
	}
	for i, f := range harness {
		if files[0][i] != files[1][i] {
			t.Fatalf("AC5: %s differs between hosts:\n%s\n%s", f, files[0][i], files[1][i])
		}
	}
	if strings.Contains(files[0][0], "npm test") {
		t.Fatalf("AC5: rules were chosen by a checkout's remote: %s", files[0][0])
	}
}
