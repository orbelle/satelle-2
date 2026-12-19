package gate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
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
	forged := "test = \"go test -count=1 ./...\"\n"

	wiringGit(t, control, "checkout", "-q", "-b", "story/process")
	candidate := commitGeneratedHarness(t, control, forged)
	if err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: control, Revision: candidate}); err != nil {
		t.Fatalf("AC1: a control candidate's generated harness was refused: %v", err)
	}

	member := wiringRepo(t)
	base := wiringGit(t, member, "rev-parse", "HEAD")
	revision := commitGeneratedHarness(t, member, forged)
	err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: member, Base: base, Revision: revision})
	if err == nil || !strings.Contains(err.Error(), hook.SettingsFile) {
		t.Fatalf("AC2: a member candidate's harness generated from its own .satelle policy was let through: %v", err)
	}
}

const staleMemberSettings = `{"model":"opus","permissions":{"defaultMode":"auto"},"autoMode":{"environment":["ado"]}}`

func staleMember(t *testing.T) (string, string) {
	t.Helper()
	member := wiringRepo(t)
	wiringWrite(t, member, hook.SettingsFile, staleMemberSettings)
	wiringGit(t, member, "add", "-f", hook.SettingsFile)
	wiringGit(t, member, "commit", "-q", "-m", "1.x settings")
	base := wiringGit(t, member, "rev-parse", "HEAD")
	wiringGit(t, member, "checkout", "-q", "-b", "story/member")
	return member, base
}

func memberCandidate(t *testing.T, member, base string, change func()) string {
	t.Helper()
	wiringGit(t, member, "checkout", "-q", "-B", "story/member", base)
	wiringWrite(t, member, "src/app.go", "package app\n")
	change()
	wiringGit(t, member, "add", "-A", "-f")
	wiringGit(t, member, "commit", "-q", "-m", "work")
	return wiringGit(t, member, "rev-parse", "HEAD")
}

func TestAC2AC6MemberCandidateWithItsMainsStaleWiringPassesWhateverTheControlHolds(t *testing.T) {
	ctx := context.Background()
	control := wiringRepo(t)
	applied := commitGeneratedHarness(t, control, "test = \"go test ./...\"\n")
	member, base := staleMember(t)
	revision := memberCandidate(t, member, base, func() {})
	scope := kernel.Scope{Write: []string{"**"}, Deny: []string{".claude/**"}}
	if err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: member, Base: base, Revision: revision, Writer: "code", Scope: scope}); err != nil {
		t.Fatalf("AC2: a member candidate whose wiring is its main's was refused: %v", err)
	}
}

func TestAC3AC6MemberCandidateThatChangesItsWiringIsRefusedNamingThePath(t *testing.T) {
	ctx := context.Background()
	control := wiringRepo(t)
	applied := commitGeneratedHarness(t, control, "test = \"go test ./...\"\n")
	member, base := staleMember(t)
	denied := kernel.Scope{Write: []string{"**"}, Deny: []string{".claude/**"}}
	open := kernel.Scope{Write: []string{"**"}}
	narrow := kernel.Scope{Write: []string{"src/**"}}
	remove := func() {
		if err := os.Remove(filepath.Join(member, hook.SettingsFile)); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		change func()
		scope  kernel.Scope
		path   string
	}{
		{"edits", func() { wiringWrite(t, member, hook.SettingsFile, `{"model":"sonnet"}`) }, open, hook.SettingsFile},
		{"adds", func() { wiringWrite(t, member, ".claude/hooks/start.sh", "exit 0\n") }, open, ".claude/hooks/start.sh"},
		{"adds beside", func() { wiringWrite(t, member, ".mcp.json", "{}") }, open, ".mcp.json"},
		{"removes outside a deny", remove, denied, hook.SettingsFile},
		{"removes outside the write scope", remove, narrow, hook.SettingsFile},
	}
	for _, tc := range cases {
		revision := memberCandidate(t, member, base, tc.change)
		err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: member, Base: base, Revision: revision, Writer: "code", Scope: tc.scope})
		if err == nil || !strings.Contains(err.Error(), strconv.Quote(tc.path)) {
			t.Errorf("AC3 %s: want a refusal naming %q, got %v", tc.name, tc.path, err)
		}
	}
	for _, scope := range []kernel.Scope{open, {Write: []string{"src/**", ".claude/**"}}, {}} {
		revision := memberCandidate(t, member, base, remove)
		if err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: member, Base: base, Revision: revision, Writer: "code", Scope: scope}); err != nil {
			t.Errorf("AC3: removing the stale file within scope %+v was refused: %v", scope, err)
		}
	}
}

func TestAC4ControlReviewWiringIgnoresTheMemberRulesAndStillComparesTheAppliedPolicy(t *testing.T) {
	ctx := context.Background()
	control := wiringRepo(t)
	applied := commitGeneratedHarness(t, control, "test = \"go test ./...\"\n")
	wiringGit(t, control, "checkout", "-q", "-b", "story/process")
	wiringWrite(t, control, hook.SettingsFile, staleMemberSettings)
	wiringGit(t, control, "add", "-f", hook.SettingsFile)
	wiringGit(t, control, "commit", "-q", "-m", "hand edit")
	edited := wiringGit(t, control, "rev-parse", "HEAD")
	open := kernel.Scope{Write: []string{"**"}}
	err := VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: control, Base: edited, Revision: edited, Writer: "code", Scope: open})
	if err == nil || !strings.Contains(err.Error(), "differs from applied policy") {
		t.Fatalf("AC4: a control candidate's hand-edited settings were let through: %v", err)
	}
	wiringGit(t, control, "rm", "-q", hook.SettingsFile)
	wiringGit(t, control, "commit", "-q", "-m", "remove")
	removed := wiringGit(t, control, "rev-parse", "HEAD")
	err = VerifyReviewWiring(ctx, control, applied, ReviewCandidate{Repo: control, Base: removed, Revision: removed, Writer: "code", Scope: open})
	if err == nil || !strings.Contains(err.Error(), "removed relative to the applied policy") {
		t.Fatalf("AC4: a control candidate removing wiring was let through: %v", err)
	}
}
