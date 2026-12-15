package integration

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// fakeV1 writes a stand-in for the Satelle 1.x binary on this machine: its
// "version" answers like 1.x and any other command prints help and exits 0,
// leaving a marker file so a test can prove it was never run for a hook.
func fakeV1(t *testing.T) (dir, marker string) {
	t.Helper()
	dir = testutil.TempDir(t)
	marker = filepath.Join(dir, "ran-hook")
	script := "#!/bin/sh\ncase \"$1\" in\nversion) echo 'satelle 1.0.332 (commit b7dd43140273)';;\n*) : > '" + marker + "'; echo 'Usage: satelle hook ...';;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "satelle"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, marker
}

// With 1.x first on PATH the shim must not run it: nothing is printed, a gap
// line is left, the next Satelle 2 run records it, and a pinned binary works.
func TestShimNeverRunsSatelle1x(t *testing.T) {
	c := newClaudeRepo(t)
	v1dir, marker := fakeV1(t)
	path := "PATH=" + v1dir + string(os.PathListSeparator) + os.Getenv("PATH")
	out := installWithPath(t, c, filepath.Dir(c.bin))
	if !strings.Contains(out, "The hooks will run "+c.bin+" (satelle 2.") {
		t.Fatalf("install did not say which binary runs: %s", out)
	}
	runtime := filepath.Join(c.root, ".satelle", "runtime")

	if got := c.shim("SessionStart", "session_start.json", "SATELLE_BIN=", path); strings.TrimSpace(got) != "" {
		t.Fatalf("1.x must print nothing through the shim: %q", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the Satelle 1.x binary was run for a hook")
	}
	if b, _ := os.ReadFile(filepath.Join(runtime, "hook-gaps.log")); !strings.Contains(string(b), "is not Satelle 2") {
		t.Fatalf("no gap line: %q", b)
	}
	// A Satelle 2 binary is used and remembered (no version probe next time).
	if got := c.shim("SessionStart", "session_start.json"); !strings.Contains(got, "additionalContext") {
		t.Fatalf("satelle 2 hook output: %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(runtime, "hook-binary-ok")); strings.TrimSpace(string(b)) != c.bin {
		t.Fatalf("verified binary not remembered: %q", b)
	}
	gaps := c.events("hook.gap")
	if len(gaps) != 1 || !strings.Contains(gaps[0].Evidence, "is not Satelle 2") {
		t.Fatalf("the gap was not recorded: %+v", gaps)
	}

	// install tells which binary the hooks run, and warns about 1.x first on PATH.
	cmdOut := installWithPath(t, c, v1dir)
	if !strings.Contains(cmdOut, "which is not Satelle 2") || !strings.Contains(cmdOut, "satelle 1.0.332") {
		t.Fatalf("install did not warn: %s", cmdOut)
	}
	// Pinning refuses 1.x, and accepts Satelle 2; the pin beats PATH.
	if out := installWithPath(t, c, v1dir, "--binary", filepath.Join(v1dir, "satelle")); !strings.Contains(out, "not Satelle 2") {
		t.Fatalf("pin of 1.x: %s", out)
	}
	if out := installWithPath(t, c, v1dir, "--binary", c.bin); !strings.Contains(out, "Pinned "+c.bin) || !strings.Contains(out, "The hooks will run "+c.bin) {
		t.Fatalf("pin: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(runtime, "hook-binary")); strings.TrimSpace(string(b)) != c.bin {
		t.Fatalf("pin file: %q", b)
	}
	if got := c.shim("SessionStart", "session_start.json", "SATELLE_BIN=", path); !strings.Contains(got, "additionalContext") {
		t.Fatalf("the pinned binary did not run ahead of 1.x on PATH: %q", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the Satelle 1.x binary was run for a hook")
	}
	if out := c.git("status", "--porcelain", "--", ".satelle"); strings.Contains(out, "hook-binary") {
		t.Fatalf("the pin is not ignored by Git: %s", out)
	}
}

// installWithPath runs install, tolerating a non-zero exit, with dir first on PATH.
func installWithPath(t *testing.T, c *claudeRepo, dir string, extra ...string) string {
	t.Helper()
	cli := &cli{t: t, bin: c.bin, env: []string{"HOME=" + filepath.Dir(c.root), "SATELLE_BIN=", "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}}
	_, out, errOut := cli.exec(c.root, "", nil, append([]string{"install", "--harness", "claude"}, extra...)...)
	return out + errOut
}

func TestInstallReportsIgnoredFiles(t *testing.T) {
	c := newClaudeRepo(t)
	ignore := filepath.Join(filepath.Dir(c.root), ".config", "git", "ignore")
	if err := os.MkdirAll(filepath.Dir(ignore), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignore, []byte(".claude/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(out, ".claude/settings.json is ignored by Git") || strings.Contains(out, "claude.manifest is ignored") {
		t.Fatalf("install did not report the ignored settings file: %s", out)
	}
	if err := os.WriteFile(ignore, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out := c.satelle(nil, "install", "--harness", "claude"); strings.Contains(out, "ignored by Git") {
		t.Fatalf("reported a file that is not ignored: %s", out)
	}
}

// A factory whose stories sit on a member other than self: install derives the
// permissions from that member's commands, and validate flags a command no such
// member declares before apply. After apply, regenerated tracked files are named.
func TestInstallDerivesPermissionsFromPlacingMembers(t *testing.T) {
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	write := func(p, body string) {
		t.Helper()
		writeFile(t, filepath.Join(c.root, p), body)
	}
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\", \"vet\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	toml := func(fac string) string {
		return "name = \"fac\"\nmode = \"observe\"\n[members.self]\n[members.app]\norigin = \"git@example.com:me/app.git\"\ndefault_workflow = \"delivery\"\n[members.app.commands]\n" + fac
	}
	write(".satelle/workflows/delivery.toml", flow)
	// vet is declared by a member no workflow places stories on.
	write(".satelle/satelle.toml", toml("test = \"go test ./...\"\n")+"[members.lib]\n[members.lib.commands]\nvet = \"go vet ./...\"\n")
	if code, out, errOut := (&cli{t: t, bin: c.bin, env: []string{"HOME=" + filepath.Dir(c.root)}}).exec(c.root, "", nil, "validate"); code == 0 ||
		!strings.Contains(out+errOut, "declared by no member that workflows place stories on") {
		t.Fatalf("validate must report it before apply (exit %d): %s%s", code, out, errOut)
	}
	write(".satelle/satelle.toml", toml("test = \"go test ./...\"\nvet = \"go vet ./...\"\n"))
	c.satelle(nil, "validate")
	c.git("add", "-A")
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "-m", "policy")
	c.satelle(nil, "policy", "apply", "main")
	out := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(out, "Generated permissions") {
		t.Fatalf("install: %s", out)
	}
	data, _ := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
	if !strings.Contains(string(data), "Bash(go test ./...)") || !strings.Contains(string(data), "Bash(go vet ./...)") {
		t.Fatalf("permissions from the placing member missing: %s", data)
	}
	// Apply again after the generated files are committed: a later revision
	// regenerates them, and the output says what to commit.
	c.git("add", "-A")
	c.git("commit", "-q", "-m", "generated")
	write(".satelle/satelle.toml", toml("test = \"go test -race ./...\"\nvet = \"go vet ./...\"\n"))
	c.git("add", "-f", ".satelle/satelle.toml")
	c.git("commit", "-q", "-m", "race")
	out = c.satelle(nil, "policy", "apply", "main")
	if !strings.Contains(out, "the regeneration changed tracked files:") || !strings.Contains(out, ".claude/settings.json") {
		t.Fatalf("apply did not say what to commit: %s", out)
	}
}

func advisoryKey(t *testing.T, out, code string) string {
	t.Helper()
	m := regexp.MustCompile("accept '(" + code + "@[^']+)'").FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no %s advisory with a key in: %s", code, out)
	}
	return m[1]
}

func TestAdvisoryAcceptedOnceIsNotRepeated(t *testing.T) {
	c := newCLI(t)
	repo, _, _ := appliedRepo(t, c)
	out := c.expect(0, repo, "validate")
	key := advisoryKey(t, out, "no-andon")
	if !strings.Contains(out, "2 advisories") && !regexp.MustCompile(`[1-9] advisories`).MatchString(out) {
		t.Fatalf("advisory count: %s", out)
	}
	c.expect(2, repo, "-actor", "claude", "advisory", "accept", key, "--why", "agents may not accept")
	c.expect(2, repo, "advisory", "accept", key)
	if out := c.expect(0, repo, "advisory", "accept", key, "--why", "no agent asks for decisions yet"); !strings.Contains(out, "accepted") {
		t.Fatal(out)
	}
	after := c.expect(0, repo, "validate")
	if strings.Contains(after, key) || !strings.Contains(after, "more accepted by the owner") || !strings.Contains(after, "no-process-route") {
		t.Fatalf("accepted advisory repeated or others hidden: %s", after)
	}
	s, err := factory.ReadSnapshot(filepath.Join(repo, ".satelle", "runtime"))
	if err != nil || s.Accepted[key].Why != "no agent asks for decisions yet" || s.Accepted[key].By == "" {
		t.Fatalf("who and why not recorded: %+v %v", s.Accepted, err)
	}
	git(t, repo, "add", "-A", ".")
	git(t, repo, "-c", "user.name=F", "-c", "user.email=f@example.com", "commit", "-qm", "policy")
	if out := c.expect(0, repo, "policy", "apply", "main"); strings.Contains(out, key) || !strings.Contains(out, "more accepted by the owner") {
		t.Fatalf("apply repeated an accepted advisory: %s", out)
	}
}

func TestPrincipalReaddKeepsOSUserAndDoneWritesBack(t *testing.T) {
	c := newCLI(t)
	repo, project, _ := appliedRepo(t, c)
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	// The owner re-adds themself, as help start once told them to: still mapped.
	c.expect(0, repo, "-actor", u.Username, "principal", "add", u.Username, "--kind", "person", "--roles", "owner,operator,intake")
	file := filepath.Join(repo, "docs", "landed.md")
	writeFile(t, file, "+++\ntitle = \"Landed work (in progress)\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nIt landed.\n")
	id := strings.TrimSpace(c.expect(0, repo, "story", "new", file)) // no -actor: the OS user still maps
	out := c.expect(0, repo, "story", "done", id, "--revision", "0b9cc07")
	if strings.Contains(out, "warning") {
		t.Fatalf("write-back warned: %s", out)
	}
	got, _ := os.ReadFile(file)
	if !strings.Contains(string(got), "id = \""+id+"\"") || !strings.Contains(string(got), "state = \"done\"") || !strings.Contains(string(got), "revision = \"0b9cc07\"") || !strings.Contains(string(got), "It landed.") {
		t.Fatalf("story file not written back: %s", got)
	}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	for _, s := range fr.Stories {
		// This bootstrap story has no workflow: it shows none, never a stale station.
		if s.ID == id && (s.State != "done" || s.Station != "") {
			t.Fatalf("a done story shows %q: %+v", s.Station, s)
		}
	}
	// The written-back file is still a valid story (state and revision parse).
	if _, err := factory.ParseStory(got); err != nil {
		t.Fatal(err)
	}
	_ = project
}

func TestHelpTeachesPrincipalAndCommands(t *testing.T) {
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "r")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	start := c.expect(0, repo, "help", "start")
	for _, want := range []string{"--os-user", "do not re-add the owner", "advisory accept"} {
		if !strings.Contains(start, want) {
			t.Errorf("help start lacks %q", want)
		}
	}
	if !strings.Contains(c.expect(0, repo, "help", "hooks"), "--binary") || !strings.Contains(c.expect(0, repo, "help", "packs"), "WHERE MEMBER COMMANDS GO") {
		t.Error("help hooks or packs lacks the new guidance")
	}
	if v := c.expect(0, repo, "version"); !strings.HasPrefix(v, "satelle 2.") {
		t.Errorf("version %q", v)
	}
}
