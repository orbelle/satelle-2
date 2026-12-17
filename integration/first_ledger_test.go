package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// substrateOnly commits and pushes a factory's Satelle 2 substrate to the
// control remote with no ledger anywhere: as a factory moved from 1.x, or
// authored on a branch and merged, before its first host.
func (f *hostFixture) substrateOnly() {
	f.t.Helper()
	f.bare("app")
	f.bare("lib")
	control := filepath.Join(f.remotes, "control.git")
	f.git(f.root, "init", "-q", "--bare", "-b", "main", control)
	repo := filepath.Join(f.root, "author", "fac")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	f.git(repo, "remote", "add", "origin", control)
	project := filepath.Join(repo, ".satelle")
	copyPack(f.t, "jidoka-delivery", project)
	writeFile(f.t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	overlayKaikaku(f.t, project)
	writeFile(f.t, filepath.Join(project, "satelle.toml"), f.settings())
	writeFile(f.t, filepath.Join(project, ".gitignore"), "/runtime/\n*.local.toml\n")
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "factory substrate, no ledger yet")
	f.git(repo, "push", "-q", "origin", "main")
}

// tracked is git ls-files plus each tracked file's content digest, and
// git status: what "changes no tracked file" compares.
func (f *hostFixture) trackedState(dir string) string {
	f.t.Helper()
	return f.git(dir, "ls-files", "-s") + "\n" + f.git(dir, "status", "--porcelain")
}

// AC1, AC2, AC3, AC5: a tracked substrate with no ledger. Plain init gives
// both paths and changes nothing; init --first-ledger creates the ledger
// with the caller as owner, changes no tracked file and prints the grants,
// policy apply and factory setup, which then work; a second --first-ledger,
// one in a linked worktree and one in a checkout joined to a hub refuse,
// naming the ledger or hub.
func TestFirstLedgerFromATrackedSubstrate(t *testing.T) {
	f := newHostFixture(t)
	f.substrateOnly()
	checkout := f.freshHost("first")
	host := filepath.Dir(checkout)

	// AC2: plain init names both paths and changes nothing.
	before := treeState(t, true, host)
	out := f.expect(1, checkout, "init")
	for _, want := range []string{"Set this host up instead", "satelle login URL", "satelle factory setup", "creates the first ledger", "satelle init --first-ledger"} {
		if !strings.Contains(out, want) {
			t.Errorf("plain init lacks %q:\n%s", want, out)
		}
	}
	if d := diffStates(before, treeState(t, true, host)); len(d) != 0 {
		t.Fatalf("plain init changed the clone: %v", d)
	}

	// AC1: the first ledger, owned by the caller, from the tracked substrate.
	tracked := f.trackedState(checkout)
	out = f.expect(0, checkout, "init", "--first-ledger")
	t.Logf("init --first-ledger:\n%s", out)
	if f.trackedState(checkout) != tracked {
		t.Fatalf("init --first-ledger changed a tracked file or left one untracked:\n%s", f.git(checkout, "status", "--porcelain"))
	}
	if _, err := os.Stat(filepath.Join(checkout, ".satelle", "runtime", factory.LedgerDB)); err != nil {
		t.Fatalf("no ledger: %v", err)
	}
	for _, want := range []string{`first ledger of factory "fac"`, "No tracked file changed", "owner ",
		"satelle principal add claude --kind agent --roles developer", "satelle principal add grok --kind agent --roles reviewer",
		"satelle policy apply main", "satelle factory setup"} {
		if !strings.Contains(out, want) {
			t.Errorf("init --first-ledger lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "principal add") > strings.Index(out, "policy apply") || strings.Index(out, "policy apply") > strings.Index(out, "factory setup") {
		t.Errorf("the next commands are out of order:\n%s", out)
	}
	raw := f.expect(0, checkout, "status", "--raw")
	var state struct {
		Authority map[string]struct {
			Person bool
			Roles  []string
		}
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatalf("status --raw: %v\n%s", err, raw)
	}
	owners := 0
	for _, p := range state.Authority {
		if p.Person && strings.Contains(strings.Join(p.Roles, ","), "owner") {
			owners++
		}
	}
	if owners != 1 || len(state.Authority) != 1 {
		t.Fatalf("the ledger's principals: %+v", state.Authority)
	}
	// The printed commands run, in order: every principal add line, then apply.
	for _, line := range regexp.MustCompile(`satelle principal add (\S+) --kind agent --roles (\S+)`).FindAllStringSubmatch(out, -1) {
		f.expect(0, checkout, "principal", "add", line[1], "--kind", "agent", "--roles", line[2])
	}
	f.expect(0, checkout, "policy", "apply", "main")
	if f.trackedState(checkout) != tracked {
		t.Fatalf("apply after the first ledger changed a tracked file:\n%s", f.git(checkout, "status", "--porcelain"))
	}

	// AC3: a second first ledger here, or in a linked worktree, refuses and
	// names the existing ledger.
	before = treeState(t, true, host)
	out = f.expect(2, checkout, "init", "--first-ledger")
	if !strings.Contains(out, filepath.Join(checkout, ".satelle", "runtime")) || !strings.Contains(out, "already holds") {
		t.Errorf("a second --first-ledger: %s", out)
	}
	linked := filepath.Join(host, "linked")
	f.git(checkout, "worktree", "add", "-q", "-b", "side", linked)
	before = treeState(t, true, host)
	out = f.expect(2, linked, "init", "--first-ledger")
	if !strings.Contains(out, filepath.Join(checkout, ".satelle", "runtime")) {
		t.Errorf("--first-ledger in a linked worktree: %s", out)
	}
	if d := diffStates(before, treeState(t, true, host)); len(d) != 0 {
		t.Fatalf("a refused --first-ledger changed: %v", d)
	}
	// A checkout joined to a hub refuses and names the hub.
	joined := f.freshHost("joined")
	writeFile(t, filepath.Join(joined, ".satelle", "hub.local.toml"), "hub = \"https://hub.example.test\"\nauth = \"login\"\n")
	out = f.expect(2, joined, "init", "--first-ledger")
	if !strings.Contains(out, "https://hub.example.test") {
		t.Errorf("--first-ledger in a joined checkout: %s", out)
	}
	if _, err := os.Stat(filepath.Join(joined, ".satelle", "runtime")); err == nil {
		t.Error("a refused --first-ledger created runtime/")
	}
	joinedLinked := filepath.Join(filepath.Dir(joined), "joined-linked")
	f.git(joined, "worktree", "add", "-q", "-b", "joined-side", joinedLinked)
	out = f.expect(2, joinedLinked, "init", "--first-ledger")
	if !strings.Contains(out, "https://hub.example.test") || !strings.Contains(out, filepath.Join(joined, ".satelle", "hub.local.toml")) {
		t.Errorf("AC3: --first-ledger in a linked worktree of a joined checkout: %s", out)
	}
	if _, err := os.Stat(filepath.Join(joinedLinked, ".satelle", "runtime")); err == nil {
		t.Error("AC3: a refused --first-ledger in a linked worktree created runtime/")
	}
	replicaHost := f.freshHost("replica")
	writeFile(t, filepath.Join(replicaHost, ".satelle", "runtime", "replica", "head"), "{}\n")
	replicaRuntime := filepath.Join(replicaHost, ".satelle", "runtime")
	out = f.expect(2, replicaHost, "init", "--first-ledger")
	if !strings.Contains(out, replicaRuntime) || !strings.Contains(out, "replica") {
		t.Errorf("AC3: --first-ledger beside a joined replica: %s", out)
	}
	replicaLinked := filepath.Join(filepath.Dir(replicaHost), "replica-linked")
	f.git(replicaHost, "worktree", "add", "-q", "-b", "replica-side", replicaLinked)
	before = treeState(t, true, filepath.Dir(replicaHost))
	out = f.expect(2, replicaLinked, "init", "--first-ledger")
	if !strings.Contains(out, replicaRuntime) || !strings.Contains(out, "replica") {
		t.Errorf("AC3: --first-ledger in a linked worktree of a joined replica: %s", out)
	}
	if d := diffStates(before, treeState(t, true, filepath.Dir(replicaHost))); len(d) != 0 {
		t.Fatalf("AC3: a refused --first-ledger beside a replica changed: %v", d)
	}

	// AC5: a 1.x satelle first on PATH: the doctor's binary check names the
	// check gates that would reach it and what pins them.
	writeFile(t, filepath.Join(f.root, "bin", "satelle"), "#!/bin/sh\necho 'satelle 1.42.0'\n")
	if err := os.Chmod(filepath.Join(f.root, "bin", "satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, text := f.satelle(checkout, "factory", "doctor", "--json")
	var report doctorJSON
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, text)
	}
	c := report.find("binary", "satelle on PATH")
	if len(c) != 1 || c[0].Status != "warn" || !strings.Contains(c[0].Detail, "Satelle 1.x") ||
		!strings.Contains(c[0].Detail, "members.self.commands.validate") || !strings.Contains(c[0].Fix, "absolute path") {
		t.Errorf("binary check with a 1.x satelle on PATH: %+v", c)
	}
}

// AC4: in a Satelle 1.x install, init, factory setup and factory doctor say
// so, change nothing and name the 1.x .satelle/ and the hook files they
// find; doctor exits 1, init and setup 2.
func TestSatelle1xInstallIsRecognised(t *testing.T) {
	f := newHostFixture(t)
	repo := filepath.Join(f.root, "old", "tools")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, ".satelle", "satelle.toml"), "[workflows]\ndefault = \"default\"\n\n[hook]\ninject = []\n\n[board]\nphases = [\"backlog\", \"done\"]\n\n[repo]\norigin = \"git@example.com:tools.git\"\n")
	writeFile(t, filepath.Join(repo, ".satelle", "workflows", "default.toml"), "name = \"default\"\n")
	writeFile(t, filepath.Join(repo, ".claude", "settings.json"), `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"satelle hook gate --harness claude"}]}]}}`)
	writeFile(t, filepath.Join(repo, ".grok", "hooks", "satelle.json"), `{"hooks":{"SessionStart":[{"hooks":[{"command":"satelle hook context --harness grok"}]}]}}`)
	writeFile(t, filepath.Join(repo, ".cursor", "hooks.json"), `{"hooks":{"stop":[{"command":"satelle hook stopcheck --harness cursor"}]}}`)
	writeFile(t, filepath.Join(repo, ".agents", "notes.md"), "not a hook file\n")
	f.git(repo, "add", ".")
	f.git(repo, "commit", "-q", "-m", "satelle 1.x")

	before := treeState(t, true, repo)
	for _, run := range []struct {
		code int
		args []string
	}{
		{2, []string{"init"}},
		{2, []string{"init", "--first-ledger"}},
		{2, []string{"factory", "setup", "--clone"}},
		{1, []string{"factory", "doctor"}},
		{1, []string{"factory", "doctor", "--json"}},
	} {
		out := f.expect(run.code, repo, run.args...)
		for _, want := range []string{"Satelle 1.x install", "made no changes", ".satelle/", ".claude/settings.json", ".grok/hooks/satelle.json", ".cursor/hooks.json"} {
			if !strings.Contains(out, want) {
				t.Errorf("satelle %v lacks %q:\n%s", run.args, want, out)
			}
		}
		if strings.Contains(out, ".agents/notes.md") {
			t.Errorf("satelle %v names a file without 1.x hooks:\n%s", run.args, out)
		}
		if d := diffStates(before, treeState(t, true, repo)); len(d) != 0 {
			t.Fatalf("satelle %v changed the repository: %v", run.args, d)
		}
	}
}
