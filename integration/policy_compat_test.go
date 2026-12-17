package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1ValidateCandidateChecksTheAppliedPolicyWithTheCandidateBinary(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	copyPack(t, "jidoka-delivery", project)
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	commit(t, repo, "delivery")
	c.expect(0, repo, "policy", "apply", "main")
	applied := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))

	var report struct {
		Revision    string
		Diagnostics kernel.Diagnostics
	}
	if err := json.Unmarshal([]byte(c.expect(0, repo, "validate", "--rev", applied, "--json")), &report); err != nil || report.Revision != applied {
		t.Fatalf("validate --json: %+v %v", report, err)
	}

	if out := c.expect(0, repo, "validate", "--candidate", c.bin); !strings.Contains(out, "compatible: the candidate") || !strings.Contains(out, applied[:7]) {
		t.Fatalf("the same build as candidate:\n%s", out)
	}

	rejecting := filepath.Join(testutil.TempDir(t), "candidate")
	writeFile(t, rejecting, `#!/bin/sh
case "$*" in *--json*) echo '{"version":"9.9.9","diagnostics":[{"Severity":"error","File":".satelle/workflows/delivery.toml","Location":"flow.stations[\"code\"]","Message":"a rule this build lacks","Consequence":"c","Suggestion":"s"}]}'; exit 2;; esac
exit 9
`)
	if err := os.Chmod(rejecting, 0o755); err != nil {
		t.Fatal(err)
	}
	member := testutil.TempDir(t)
	git(t, member, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(member, "a"), "a\n")
	git(t, member, "add", ".")
	git(t, member, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	base := strings.TrimSpace(git(t, member, "rev-parse", "HEAD"))
	git(t, member, "checkout", "-q", "-b", "story")
	writeFile(t, filepath.Join(member, "b"), "b\n")
	git(t, member, "add", ".")
	git(t, member, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "tighten")
	git(t, member, "checkout", "-q", "main")
	git(t, member, "-c", "user.name=T", "-c", "user.email=t@example.com", "merge", "-q", "--no-ff", "-m", "Merge sto_0123abcd: Tighten a rule", "story")
	code, out, _ := c.exec(member, "", []string{"SATELLE_CONTROL=" + repo, "SATELLE_POLICY=" + applied, "SATELLE_BASE=" + base}, "validate", "--candidate", rejecting)
	if code != 2 || !strings.Contains(out, "SATELLE-FINDING policy-compat") || !strings.Contains(out, "a rule this build lacks") ||
		!strings.Contains(out, "introduced by sto_0123abcd") || !strings.Contains(out, applied[:12]) {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
