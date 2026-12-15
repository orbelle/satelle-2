package integration

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

func TestValidatePolicyAtRevision(t *testing.T) {
	clearSatelleEnv(t)
	bin := testutil.Executable(testutil.TempDir(t), "satelle")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	repo := testutil.TempDir(t)
	sub := filepath.Join(repo, "src")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	validate := func(exit int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"validate"}, args...)...)
		cmd.Dir = sub
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
			t.Fatalf("validate %v: expected exit %d: %v: %s", args, exit, err, out)
		}
		return string(out)
	}
	project := filepath.Join(repo, ".satelle")
	example, err := fs.Sub(policy.Packs, "packs/jidoka-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(project, example); err != nil {
		t.Fatal(err)
	}
	// D2: jidoka-delivery as shipped contains unbuilt plan and pr stations;
	// validate must report them as errors rather than a clean result.
	unbuilt := validate(2)
	for _, want := range []string{`station "plan" declares outputs`, `agent station "plan" declares no worktree`, `action "rebase" at station "pr" runs no command`, "satelle attach"} {
		if !strings.Contains(unbuilt, want) {
			t.Fatalf("shipped jidoka-delivery missing %q:\n%s", want, unbuilt)
		}
	}
	// Replace delivery.toml with a runnable workflow (without unbuilt plan/pr)
	// to exercise committed vs working-tree validation and --plan.
	if err := os.WriteFile(filepath.Join(project, "workflows", "delivery.toml"), []byte(runnableDeliveryTOML), 0600); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("add", ".satelle")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "policy")
	sha := git("rev-parse", "HEAD")
	p, _, err := policy.Validate(repo, "HEAD", nil)
	if err != nil || p.Revision != sha {
		t.Fatalf("policy not pinned to %s: %+v %v", sha, p, err)
	}
	plan := validate(0, "--plan")
	for _, want := range []string{"delivery/code", "permission-mode=acceptEdits", `scope.write=["**"]`, `scope.deny=[".satelle/**"`, `commands=["test" "vet"]`, `gates=["scope:observe"]`, "no-andon"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("missing %q: %s", want, plan)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("workflows/broken.toml", `name="broken"
kind="custom"
prefix="cus"
version=1
start="write"
[stations]
write={agent="claude",role="developer",worktree=true,gates=["approve"],return="write",next="lost"}`)
	got := validate(2)
	for _, want := range []string{"workflows/broken.toml", "rounds", "scope gate", "no-stop-at-source", "no-independent-check", "no-process-route", "no-andon", "consequence:", "repair:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	write("gates.toml", "invalid = [")
	if got := validate(2); !strings.Contains(got, "gates.toml:") {
		t.Fatal(got)
	}
	if got := validate(0, "--rev", "HEAD", "--plan"); got != plan {
		t.Fatalf("working tree affected committed policy: %s", got)
	}
	if err := os.Rename(project, filepath.Join(repo, "aside")); err != nil {
		t.Fatal(err)
	}
	if got := validate(0, "--plan", "--rev", sha); got != plan {
		t.Fatalf("missing worktree policy affected revision: %s", got)
	}
	validate(1, "--rev", "not-a-commit")
	validate(1, "--rev=--help")
	validate(1, "extra")
}

// runnableDeliveryTOML is jidoka-delivery's workflow without the unbuilt plan
// (outputs/tree-less agent) and pr (a rebase that opens a pull request) stations.
const runnableDeliveryTOML = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"

[stations]
backlog = { gates = ["story-shape"], return = "backlog", rounds = 2, next = "code" }
unit = { gates = ["unit", "vet"], return = "code", rounds = 3, next = "approval" }
approval = { gates = ["cold-review", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }

[stations.code]
role = "developer"
agent = "claude"
skill = "coder"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**", ".claude/**", ".grok/**", ".pi/**", ".cursor/**"]
commands = ["test", "vet"]
gates = ["scope"]
return = "code"
rounds = 3
next = "unit"
`

// D2, D5, D11, D12 through the satelle validate CLI.
func TestValidateCatchesBuildGapsHarnessRulesPlaceholdersAndApproval(t *testing.T) {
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
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer")

	// D12: owner (a person) holds reviewer, no independent reviewer agent does ->
	// "the approval cannot run" is an ERROR, not an acceptable advisory.
	c.expect(0, repo, "principal", "add", "person-rev", "--kind", "person", "--roles", "reviewer")
	out := c.expect(2, repo, "validate")
	if !strings.Contains(out, "error:") || !strings.Contains(out, "the approval cannot run") {
		t.Fatalf("D12 expected error:\n%s", out)
	}
	if strings.Contains(out, "accept: satelle advisory accept 'no-independent-check@") {
		t.Fatalf("D12 offered advisory accept for an error:\n%s", out)
	}
	c.expect(0, repo, "advisory", "accept", "no-independent-check@.satelle/workflows/delivery.toml:flow.stations[\"approval\"].gates[1]", "--why", "trying to accept an error")
	out = c.expect(2, repo, "validate")
	if !strings.Contains(out, "the approval cannot run") {
		t.Fatalf("D12 error was accepted away:\n%s", out)
	}

	// Grant reviewer to grok (independent family) -> clean.
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	c.expect(0, repo, "validate")

	// D5: compound/substituted station command fails validate before apply.
	satPath := filepath.Join(project, "satelle.toml")
	origSat := read(t, satPath)
	writeFile(t, satPath, strings.Replace(origSat, `test = "go test -race -count=1 ./..."`, `test = "XDG_CACHE_HOME=$(mktemp -d) go test -race -count=1 ./..."`, 1))
	out = c.expect(2, repo, "validate")
	if !strings.Contains(out, "chains or substitutes commands") {
		t.Fatalf("D5 expected harness-rule rejection:\n%s", out)
	}
	writeFile(t, satPath, origSat)

	// D11: {model} in reviewer launch fails validate.
	agPath := filepath.Join(project, "agents.toml")
	origAg := read(t, agPath)
	writeFile(t, agPath, strings.Replace(origAg, `launch = ["agy", "-p", "{prompt}"]`, `launch = ["agy", "--model", "{model}", "-p", "{prompt}"]`, 1))
	out = c.expect(2, repo, "validate")
	if !strings.Contains(out, "{model}") || !strings.Contains(out, "judge launcher does not expand") {
		t.Fatalf("D11 expected unexpanded placeholder error:\n%s", out)
	}
	writeFile(t, agPath, origAg)
	c.expect(0, repo, "validate")
}
