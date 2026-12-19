package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// sto_b1a7c306: the generated claude harness files are committed by the
// process story that changes the policy, validate refuses drift, and policy
// apply never leaves them modified in the control checkout. It covers apply
// on a clean checkout, on a drifted revision, and ff-merge after apply (AC5).
func TestPolicyApplyLeavesTheControlCheckoutClean(t *testing.T) {
	c := newClaudeRepo(t)
	run := &cli{t: t, bin: c.bin, env: gitEnv(filepath.Dir(c.root))}
	harness := []string{".claude/settings.json", ".satelle/harness/claude.manifest"}
	read := func(dir, rel string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	gitIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = commandEnv(t)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	porcelain := func() string {
		t.Helper()
		return gitIn(c.root, append([]string{"status", "--porcelain", "--"}, harness...)...)
	}
	commitAll := func(dir, msg string) {
		t.Helper()
		gitIn(dir, "add", "-A")
		gitIn(dir, append([]string{"add", "-f"}, harness...)...) // a user-level ignore of .claude/ must not hide them
		gitIn(dir, "add", "-f", ".satelle/satelle.toml")
		if _, err := os.Stat(filepath.Join(dir, ".satelle", "workflows")); err == nil {
			gitIn(dir, "add", "-f", ".satelle/workflows")
		}
		gitIn(dir, "commit", "-q", "-m", msg)
	}
	applied := func() string {
		t.Helper()
		s, err := factory.ReadSnapshot(filepath.Join(c.root, ".satelle", "runtime"))
		if err != nil {
			t.Fatal(err)
		}
		if s.Policy == nil {
			return ""
		}
		return s.Policy.Revision
	}

	// The control checkout carries a blank install, committed.
	c.satelle(nil, "install", "--harness", "claude")
	commitAll(c.root, "blank harness")
	blankSettings := read(c.root, harness[0])

	// A process story's worktree, as satelle open prepares one: its branch and
	// the pointer naming the factory and item.
	wt := filepath.Join(filepath.Dir(c.root), "wt")
	gitIn(c.root, "worktree", "add", "-q", "-b", "story/sto_proc", wt)
	gitDir := gitIn(wt, "rev-parse", "--absolute-git-dir")
	pointer, _ := json.Marshal(map[string]string{"project": filepath.Join(c.root, ".satelle"), "item": "sto_proc"})
	if err := os.WriteFile(filepath.Join(gitDir, "satelle.json"), pointer, 0o644); err != nil {
		t.Fatal(err)
	}
	toml := func(test string) string {
		return "name = \"demo\"\nmode = \"observe\"\n[orchestrator]\nharness = \"claude\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"" + test + "\"\n"
	}
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"

	// AC4: edit policy, install in the worktree: the two files are written
	// there, from its policy, and not in the control checkout; validate passes.
	writeFile(t, filepath.Join(wt, ".satelle", "satelle.toml"), toml("go test ./..."))
	writeFile(t, filepath.Join(wt, ".satelle", "workflows", "delivery.toml"), flow)
	if out := run.expect(0, wt, "install", "--harness", "claude"); !strings.Contains(out, "story worktree's policy") {
		t.Fatalf("AC4: install in the worktree: %s", out)
	}
	if !strings.Contains(string(read(wt, harness[0])), "Bash(go test ./...)") || !strings.Contains(string(read(wt, harness[0])), "PostToolUse") {
		t.Fatalf("AC4: the worktree's settings were not generated from its policy: %s", read(wt, harness[0]))
	}
	if !bytes.Equal(read(c.root, harness[0]), blankSettings) || porcelain() != "" {
		t.Fatalf("AC4: install in the worktree wrote the control checkout: %s", porcelain())
	}
	if _, err := os.Stat(filepath.Join(wt, ".satelle", "runtime")); err == nil {
		t.Fatal("AC4: install in the worktree wrote runtime launch settings there")
	}
	run.expect(0, wt, "validate")
	commitAll(wt, "delivery policy with its harness files")

	// AC1: merge, apply on a clean checkout: nothing written, status clean,
	// and a following ff-merge succeeds.
	gitIn(c.root, "merge", "--ff-only", "-q", "story/sto_proc")
	rev := gitIn(c.root, "rev-parse", "HEAD")
	out := c.satelle(nil, "policy", "apply", "main")
	if !strings.Contains(out, "applied policy "+rev) || !strings.Contains(out, "nothing written") {
		t.Fatalf("AC1: apply: %s", out)
	}
	if st := porcelain(); st != "" {
		t.Fatalf("AC1: apply left the harness files modified:\n%s", st)
	}
	if _, err := os.Stat(filepath.Join(c.root, ".satelle", "runtime", "harness", rev, "claude-settings.json")); err != nil {
		t.Fatalf("AC1: apply must still write the runtime launch settings: %v", err)
	}
	c.satelle(nil, "validate")
	writeFile(t, filepath.Join(wt, "NOTES.md"), "next\n")
	commitAll(wt, "notes")
	gitIn(c.root, "merge", "--ff-only", "-q", "story/sto_proc")

	// AC2: a policy change committed without its harness files is drift:
	// validate exits non-zero naming each file and the repair.
	writeFile(t, filepath.Join(wt, ".satelle", "satelle.toml"), toml("go test -count=1 ./..."))
	commitAll(wt, "policy without harness")
	gitIn(c.root, "merge", "--ff-only", "-q", "story/sto_proc")
	for _, dir := range []string{c.root, wt} {
		code, stdout, stderr := run.exec(dir, "", nil, "validate")
		msg := stdout + stderr
		if code == 0 || !strings.Contains(msg, harness[0]) || !strings.Contains(msg, harness[1]) || !strings.Contains(msg, "run satelle install --harness claude and commit") {
			t.Fatalf("AC2: validate in %s (exit %d): %s", dir, code, msg)
		}
	}
	// AC2 with --rev: the files committed at the commit policy.Validate
	// resolved are checked, from either checkout.
	drifted := gitIn(c.root, "rev-parse", "HEAD")
	for _, dir := range []string{c.root, wt} {
		code, stdout, stderr := run.exec(dir, "", nil, "validate", "--rev", drifted)
		msg := stdout + stderr
		if code == 0 || !strings.Contains(msg, harness[0]) || !strings.Contains(msg, harness[1]) || !strings.Contains(msg, "run satelle install --harness claude and commit") {
			t.Fatalf("AC2: validate --rev %s in %s (exit %d): %s", drifted, dir, code, msg)
		}
	}

	// AC3: apply of the drifted revision refuses before the ledger or any
	// file changes, names the files and says a process story must commit them.
	before := applied()
	settingsBefore, manifestBefore := read(c.root, harness[0]), read(c.root, harness[1])
	code, stdout, stderr := run.exec(c.root, "", nil, "policy", "apply", "main")
	msg := stdout + stderr
	if code == 0 || !strings.Contains(msg, harness[0]) || !strings.Contains(msg, harness[1]) || !strings.Contains(msg, "a process story must commit them") {
		t.Fatalf("AC3: apply of a drifted revision (exit %d): %s", code, msg)
	}
	if applied() != before || !bytes.Equal(read(c.root, harness[0]), settingsBefore) || !bytes.Equal(read(c.root, harness[1]), manifestBefore) || porcelain() != "" {
		t.Fatalf("AC3: the refused apply changed the ledger (%s -> %s) or a file: %s", before, applied(), porcelain())
	}

	// The process story repairs it in its worktree; then apply succeeds clean.
	run.expect(0, wt, "install", "--harness", "claude")
	run.expect(0, wt, "validate")
	commitAll(wt, "regenerated harness")
	gitIn(c.root, "merge", "--ff-only", "-q", "story/sto_proc")
	fixed := gitIn(c.root, "rev-parse", "HEAD")
	if out := c.satelle(nil, "policy", "apply", "main"); !strings.Contains(out, "applied policy "+fixed) || !strings.Contains(out, "nothing written") {
		t.Fatalf("apply after the repair: %s", out)
	}
	if !strings.Contains(string(read(c.root, harness[0])), "Bash(go test -count=1 ./...)") || porcelain() != "" {
		t.Fatalf("after the repair: %s", porcelain())
	}
	writeFile(t, filepath.Join(wt, "NOTES.md"), "again\n")
	commitAll(wt, "notes again")
	gitIn(c.root, "merge", "--ff-only", "-q", "story/sto_proc")

	// AC2 with --rev reads the named commit, not the working tree: the
	// repaired worktree still reports the drifted commit, and passes the fixed one.
	if code, stdout, stderr := run.exec(wt, "", nil, "validate", "--rev", drifted); code == 0 || !strings.Contains(stdout+stderr, "harness drift") {
		t.Fatalf("AC2: validate --rev %s after the repair (exit %d): %s%s", drifted, code, stdout, stderr)
	}
	run.expect(0, wt, "validate", "--rev", fixed)

	// AC2: a harness file that cannot be read fails the check closed; it is
	// never taken as "not installed".
	settings := filepath.Join(wt, harness[0])
	saved := read(wt, harness[0])
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(settings, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run.exec(wt, "", nil, "validate"); code == 0 || !strings.Contains(stdout+stderr, "cannot be checked") {
		t.Fatalf("AC2: validate with an unreadable %s (exit %d): %s%s", harness[0], code, stdout, stderr)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, string(saved))
	run.expect(0, wt, "validate")
}
