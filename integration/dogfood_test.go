package integration

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

// fakeV1 writes a stand-in for the Satelle 1.x binary on this machine: its
// "version" answers like 1.x and any other command prints help and exits 0,
// leaving a marker file so a test can prove it was never run for a hook.
func fakeV1(t *testing.T) (dir, marker string) {
	t.Helper()
	dir = testutil.TempDir(t)
	marker = filepath.Join(dir, "ran-hook")
	script := "#!/bin/sh\ncase \"$1\" in\nversion) echo 'satelle 1.0.332 (commit b7dd43140273)';;\nhook) : > '" + marker + "'; echo 'Usage: satelle hook ...';;\n*) echo \"satelle: unknown command \\\"$1\\\" for \\\"satelle\\\"\" >&2; exit 1;;\nesac\nexit 0\n"
	if err := writeLocked(filepath.Join(dir, "satelle"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, marker
}

// With 1.x first on PATH the shim must not run it: nothing is printed, a gap
// line is left, the next Satelle 2 run records it, and a pinned binary works.
func TestShimNeverRunsSatelle1x(t *testing.T) {
	t.Parallel()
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
	cli := &cli{t: t, bin: c.bin, env: append(gitEnv(filepath.Dir(c.root)), "SATELLE_BIN=", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))}
	_, out, errOut := cli.exec(c.root, "", nil, append([]string{"install", "--harness", "claude"}, extra...)...)
	return out + errOut
}

func TestInstallReportsIgnoredFiles(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	ignore := filepath.Join(filepath.Dir(c.root), ".config", "git", "ignore")
	if err := os.MkdirAll(filepath.Dir(ignore), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(ignore, []byte(".claude/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(out, ".claude/settings.json is ignored by Git") || strings.Contains(out, "claude.manifest is ignored") {
		t.Fatalf("install did not report the ignored settings file: %s", out)
	}
	if err := writeLocked(ignore, nil, 0o644); err != nil {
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
	t.Parallel()
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	write := func(p, body string) {
		t.Helper()
		writeFile(t, filepath.Join(c.root, p), body)
	}
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\", \"vet\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	toml := func(fac string) string {
		return "name = \"fac\"\nmode = \"observe\"\n[orchestrator]\nharness = \"claude\"\n[members.self]\n[members.app]\norigin = \"git@example.com:me/app.git\"\ndefault_workflow = \"delivery\"\n[members.app.commands]\n" + fac
	}
	write(".satelle/workflows/delivery.toml", flow)
	write(".satelle/workflows/docs.toml", "name = \"docs\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"done\"\n[stations.done]\nterminal = true\n")
	// vet is declared by a member no workflow places stories on.
	write(".satelle/satelle.toml", toml("test = \"go test ./...\"\n")+"[members.lib]\ndefault_workflow = \"docs\"\n[members.lib.commands]\nvet = \"go vet ./...\"\n")
	if code, out, errOut := (&cli{t: t, bin: c.bin, env: gitEnv(filepath.Dir(c.root))}).exec(c.root, "", nil, "validate"); code == 0 ||
		!strings.Contains(out+errOut, "no member declares every command workflow") {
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
	// whose policy changes the rules without them is drift (sto_b1a7c306):
	// apply refuses, names what to commit and writes nothing, even over an
	// unrelated local file and an uncommitted hand edit of the settings.
	c.git("add", "-A")
	c.git("add", "-f", ".claude/settings.json") // a user-level ignore of .claude/ must not hide it from this test
	c.git("commit", "-q", "-m", "generated")
	write(".satelle/satelle.toml", toml("test = \"go test -race ./...\"\nvet = \"go vet ./...\"\n"))
	c.git("add", "-f", ".satelle/satelle.toml")
	c.git("commit", "-q", "-m", "race")
	write(".claude/local-notes.md", "mine\n")
	settings, _ := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
	edited := strings.Replace(string(settings), "{", "{\n  \"env\": {\"X\": \"1\"},", 1)
	write(".claude/settings.json", edited)
	code, stdout, stderr := (&cli{t: t, bin: c.bin, env: gitEnv(filepath.Dir(c.root))}).exec(c.root, "", nil, "policy", "apply", "main")
	if out := stdout + stderr; code == 0 || !strings.Contains(out, "harness drift") || !strings.Contains(out, ".claude/settings.json") || !strings.Contains(out, "a process story must commit them") {
		t.Fatalf("apply of a drifted revision (exit %d): %s", code, out)
	} else if strings.Contains(out, "local-notes") {
		t.Fatalf("apply claimed an unrelated file as generated: %s", out)
	}
	if now, _ := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json")); string(now) != edited {
		t.Fatalf("a refused apply rewrote the settings: %s", now)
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
	t.Parallel()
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
	t.Parallel()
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
	id := firstLine(c.expect(0, repo, "story", "new", file)) // no -actor: the OS user still maps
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
	t.Parallel()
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

// copyExecutable writes a copy of src as dst (writeLocked: no fork holds it
// open, so it runs at once).
func copyExecutable(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(dst, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

func countLines(path string) int {
	b, _ := os.ReadFile(path)
	return strings.Count(string(b), "\n")
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// One process identifies and runs the hook: exactly one invocation per call, of
// the Satelle 2-only command; 1.x is never asked to run a hook (it rejects the
// command), and a hook that fails, prints then fails, stalls or ignores TERM
// yields empty stdout, exit 0 and a gap.
func TestShimIsOneProcessAndNeverTrustsAFailingHook(t *testing.T) {
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	runtime := filepath.Join(c.root, ".satelle", "runtime")
	gapsLog := filepath.Join(runtime, "hook-gaps.log")

	// Exactly one process per hook call.
	dir := testutil.TempDir(t)
	calls := filepath.Join(dir, "calls")
	wrapper := filepath.Join(dir, "satelle")
	if err := writeLocked(wrapper, []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\nexec '"+c.bin+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+wrapper)
	}
	if b := mustRead(t, calls); b != strings.Repeat("hook-v2 claude PreToolUse\n", 4) {
		t.Fatalf("expected exactly one hook-v2 process per call, got:\n%s", b)
	}

	// 1.x rejects hook-v2: it is never asked to run a hook, and a gap is left.
	v1dir, marker := fakeV1(t)
	gaps := countLines(gapsLog)
	if out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+filepath.Join(v1dir, "satelle")); strings.TrimSpace(out) != "" {
		t.Fatalf("1.x printed through the shim: %q", out)
	}
	if _, err := os.Stat(marker); err == nil || countLines(gapsLog) != gaps+1 {
		t.Fatalf("1.x ran a hook (%v) or no gap was left", err)
	}

	scripts := testutil.TempDir(t)
	script := func(name, body string) string {
		p := filepath.Join(scripts, name)
		if err := writeLocked(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	deny := "echo '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\"}}'"
	cases := []struct {
		name, bin, gap string
		slow           bool
	}{
		{"prints a decision then fails", script("failing", deny+"; exit 3"), "failed (exit 3)", false},
		{"stalls after printing a decision", script("stalled", deny+"; exec sleep 30"), "failed (exit 124)", true},
		{"ignores TERM", script("stubborn", "trap '' TERM; "+deny+"; sleep 30"), "failed (exit", true},
		{"a descendant keeps the output open", script("lingering", deny+"; sleep 30 & exec sleep 30"), "failed (exit", true},
	}
	// The cases run at once: three of them wait out the shim's 8 second
	// budget, and each leaves a gap naming its own binary, so they need not
	// queue behind one another.
	_, haveTimeout := exec.LookPath("timeout")
	assertShimBoundInsideHarnessBudget(t, c.root, "PreToolUse")
	gaps = countLines(gapsLog)
	type result struct {
		out  string
		err  error
		took time.Duration
	}
	results := make([]result, len(cases))
	var wg sync.WaitGroup
	ran := 0
	for i, tc := range cases {
		if tc.slow && haveTimeout != nil {
			continue // without the timeout utility a stall is unbounded, as help hooks says
		}
		ran++
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			out, err := c.shimRun("PreToolUse", "pre_write.json", "SATELLE_BIN="+tc.bin) // fails unless exit 0
			results[i] = result{out, err, time.Since(start)}
		}()
	}
	wg.Wait()
	b, _ := os.ReadFile(gapsLog)
	if countLines(gapsLog) != gaps+ran {
		t.Errorf("want %d new gaps: %q", ran, b)
	}
	for i, tc := range cases {
		if tc.slow && haveTimeout != nil {
			continue
		}
		r := results[i]
		if r.err != nil {
			t.Errorf("%s: %v", tc.name, r.err)
			continue
		}
		if strings.TrimSpace(r.out) != "" {
			t.Errorf("%s: forwarded %q", tc.name, r.out)
		}
		if r.took > shimCut {
			t.Errorf("%s: took %v, so the shim did not cut the hook", tc.name, r.took)
		}
		if !strings.Contains(string(b), tc.bin+" hook-v2 "+tc.gap) {
			t.Errorf("%s: gap not recorded: %q", tc.name, b)
		}
	}
}

const shimCut = 20 * time.Second

func assertShimBoundInsideHarnessBudget(t *testing.T, root, event string) {
	t.Helper()
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string  `json:"command"`
				Timeout float64 `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(root, ".claude", "settings.json"))), &cfg); err != nil {
		t.Fatal(err)
	}
	entries := cfg.Hooks[event]
	if len(entries) == 0 || len(entries[0].Hooks) == 0 {
		t.Fatalf("no %s hook installed", event)
	}
	h := entries[0].Hooks[0]
	m := regexp.MustCompile(`timeout -k (\d+) (\d+) `).FindStringSubmatch(h.Command)
	if m == nil {
		t.Fatalf("%s shim does not bound its hook: %s", event, h.Command)
	}
	var kill, term float64
	fmt.Sscan(m[1], &kill)
	fmt.Sscan(m[2], &term)
	if h.Timeout <= 0 || term+kill >= h.Timeout {
		t.Fatalf("%s shim bound %vs plus %vs is not inside the harness budget %vs", event, term, kill, h.Timeout)
	}
	if time.Duration(h.Timeout)*time.Second >= shimCut {
		t.Fatalf("harness budget %vs is not below the shim cut %v", h.Timeout, shimCut)
	}
}

// A successful hook whose descendant outlives it must not hold the shim: its
// output arrives and the shim returns inside the budget.
func TestShimIsNotHeldByADescendantOfASuccessfulHook(t *testing.T) {
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("no timeout utility")
	}
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	assertShimBoundInsideHarnessBudget(t, c.root, "PreToolUse")
	bin := filepath.Join(testutil.TempDir(t), "satelle")
	if err := writeLocked(bin, []byte("#!/bin/sh\nsleep 30 &\necho '{\"ok\":true}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+bin)
	if strings.TrimSpace(out) != "{\"ok\":true}" || time.Since(start) > 10*time.Second {
		t.Fatalf("output %q after %v", out, time.Since(start))
	}
}

// A refused install keeps the pin that was there.
func TestRefusedInstallKeepsThePin(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	runtime := filepath.Join(c.root, ".satelle", "runtime")
	installWithPath(t, c, filepath.Dir(c.bin), "--binary", c.bin)
	if got := strings.TrimSpace(mustRead(t, filepath.Join(runtime, "hook-binary"))); got != c.bin {
		t.Fatalf("pin %q", got)
	}
	// Forget the manifest: the registered handlers now look foreign, so install refuses.
	if err := os.Remove(filepath.Join(c.root, ".satelle", "harness", "claude.manifest")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(testutil.TempDir(t), "satelle")
	copyExecutable(t, c.bin, other)
	if out := installWithPath(t, c, filepath.Dir(c.bin), "--binary", other); !strings.Contains(out, "which Satelle did not write") {
		t.Fatalf("install was not refused: %s", out)
	}
	if got := strings.TrimSpace(mustRead(t, filepath.Join(runtime, "hook-binary"))); got != c.bin {
		t.Fatalf("a refused install replaced the pin with %q", got)
	}
}

// The release-train land command and script agree (S22): the declared
// command passes the tested sha, the member main and its remote; the script
// pushes exactly that revision to main only as a fast-forward (never forced,
// no forge, no pull request) and fails clearly with no arguments.
func TestLandCommandAndScriptAgree(t *testing.T) {
	t.Parallel()
	dir, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	command := p.Members["self"].Commands["land"]
	pattern, err := hook.Pattern(command)
	if err != nil || pattern != "sh */land.sh * * *" || !strings.HasPrefix(command, "sh {scripts}/land.sh ") {
		t.Fatalf("declared command %q gives %q, %v", command, pattern, err)
	}
	// The fixture identity is the process's (TestMain).
	root := testutil.TempDir(t)
	origin := filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	work := filepath.Join(root, "work")
	git(t, root, "clone", "-q", origin, work)
	body, _ := fs.ReadFile(dir, "scripts/land.sh")
	writeFile(t, filepath.Join(work, ".satelle", "scripts", "land.sh"), string(body))
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "push", "-q", "origin", "HEAD:refs/heads/main")
	base := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(work, "a.txt"), "a\n")
	git(t, work, "add", "a.txt")
	git(t, work, "commit", "-q", "-m", "tested candidate")
	tested := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	git(t, work, "checkout", "-q", "--detach", base)
	writeFile(t, filepath.Join(work, "b.txt"), "b\n")
	git(t, work, "add", "b.txt")
	git(t, work, "commit", "-q", "-m", "a sibling of the candidate")
	sibling := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	run := func(cmd string) (int, string) {
		c := exec.Command("sh", "-c", cmd)
		c.Dir = work
		c.Env = commandEnv(t)
		out, err := c.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return code, string(out)
	}
	remoteMain := func() string { return strings.Fields(git(t, work, "ls-remote", "origin", "refs/heads/main"))[0] }
	if code, out := run("sh .satelle/scripts/land.sh"); code != 2 || !strings.Contains(out, "usage: land.sh SHA MAIN") {
		t.Fatalf("no arguments: %d %s", code, out)
	}
	fill := func(sha string) string {
		return strings.NewReplacer("{scripts}", ".satelle/scripts", "{sha}", sha, "{main}", "main", "{remote}", "origin").Replace(command)
	}
	if code, out := run(fill(tested)); code != 0 || remoteMain() != tested {
		t.Fatalf("fast-forward: %d %s (main %s)", code, out, remoteMain())
	}
	if code, out := run(fill(sibling)); code != 1 || !strings.Contains(out, "not a fast-forward") || remoteMain() != tested {
		t.Fatalf("a revision that is not a fast-forward was pushed: %d %s (main %s)", code, out, remoteMain())
	}
	if strings.Contains(string(body), "--force") || strings.Contains(string(body), "\ngh ") {
		t.Fatal("the default land script forces or lands through a forge")
	}
}

// S22 rework, must-fix 3: land.sh reads main from a ref of its own, never
// the shared FETCH_HEAD. While other fetches in the same repository write
// FETCH_HEAD with a branch the candidate descends from, the script still
// judges against the real main and refuses with its own message, naming
// main's commit; it leaves no ref behind.
func TestLandScriptJudgesMainNotFetchHead(t *testing.T) {
	t.Parallel()
	pack, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture identity is the process's (TestMain).
	root := testutil.TempDir(t)
	origin := filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	work := filepath.Join(root, "work")
	git(t, root, "clone", "-q", origin, work)
	body, _ := fs.ReadFile(pack, "scripts/land.sh")
	writeFile(t, filepath.Join(work, ".satelle", "scripts", "land.sh"), string(body))
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	git(t, work, "push", "-q", "origin", "HEAD:refs/heads/story", "HEAD:refs/heads/main")
	writeFile(t, filepath.Join(work, "moved.txt"), "moved\n")
	git(t, work, "add", "moved.txt")
	git(t, work, "commit", "-q", "-m", "main moved")
	git(t, work, "push", "-q", "origin", "HEAD:refs/heads/main")
	moved := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	git(t, work, "checkout", "-q", "--detach", base)
	writeFile(t, filepath.Join(work, "c.txt"), "c\n")
	git(t, work, "add", "c.txt")
	git(t, work, "commit", "-q", "-m", "candidate on the old main")
	candidate := strings.TrimSpace(git(t, work, "rev-parse", "HEAD"))
	fetchEnv := commandEnv(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				fetch := exec.Command("git", "-C", work, "fetch", "-q", "--no-tags", "origin", "refs/heads/story")
				fetch.Env = fetchEnv
				_ = fetch.Run()
			}
		}()
	}
	var bad []string
	for i := range 25 {
		c := exec.Command("sh", ".satelle/scripts/land.sh", candidate, "main", "origin")
		c.Dir = work
		c.Env = commandEnv(t)
		out, err := c.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "land: "+candidate+" is not a fast-forward of origin/main ("+moved+")") {
			bad = append(bad, fmt.Sprintf("run %d: %v %s", i, err, out))
		}
	}
	close(stop)
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("land.sh judged against something other than main %s: %v", moved, bad)
	}
	if main := strings.Fields(git(t, work, "ls-remote", "origin", "refs/heads/main"))[0]; main != moved {
		t.Fatalf("main moved to %s", main)
	}
	if refs := strings.TrimSpace(git(t, work, "for-each-ref", "refs/satelle")); refs != "" {
		t.Fatalf("land.sh left refs: %s", refs)
	}
}

// story done writes only the file that is the story: a path reused by another
// story is left alone with a warning, and a title spanning lines that holds a
// line beginning "state =" survives.
func TestStoryDoneWritesOnlyTheStoryFile(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _ := appliedRepo(t, c)
	a := filepath.Join(repo, "docs", "a.md")
	writeFile(t, a, "+++\ntitle = \"First\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nA.\n")
	idA := firstLine(c.expect(0, repo, "story", "new", a))
	b := filepath.Join(repo, "docs", "b.md")
	writeFile(t, b, "+++\ntitle = \"Second\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nB.\n")
	idB := firstLine(c.expect(0, repo, "story", "new", b))
	writeFile(t, a, mustRead(t, b)) // story B now occupies A's path
	out := c.expect(0, repo, "story", "done", idA, "--revision", "0b9cc07")
	if !strings.Contains(out, "warning") || !strings.Contains(out, "now holds story "+idB) {
		t.Fatalf("no warning for a reused path: %s", out)
	}
	if mustRead(t, a) != mustRead(t, b) || strings.Contains(mustRead(t, a), "state") {
		t.Fatalf("another story's file was written: %s", mustRead(t, a))
	}

	m := filepath.Join(repo, "docs", "m.md")
	writeFile(t, m, "+++\ntitle = \"\"\"\nstate = \"sneaky\"\nmore\"\"\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nM.\n")
	idM := firstLine(c.expect(0, repo, "story", "new", m))
	if out := c.expect(0, repo, "story", "done", idM, "--revision", "0b9cc07"); strings.Contains(out, "warning") {
		t.Fatalf("multiline title: %s", out)
	}
	st, err := factory.ParseStory([]byte(mustRead(t, m)))
	if err != nil || st.State != "done" || st.Revision != "0b9cc07" || !strings.Contains(st.Title, "state = \"sneaky\"") {
		t.Fatalf("story after done: %+v %v", st, err)
	}
}

// Both placements the review named go through validate, apply and install and
// agree: (A) two story workflows, no defaults, self declares the commands (a
// story names its workflow); (B) a sole workflow, self empty but matching the
// control repository's origin, app runs it.
func TestValidateApplyAndInstallAgreeOnPlacements(t *testing.T) {
	t.Parallel()
	flow := func(name, commands string) string {
		return "name = \"" + name + "\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\n" + commands + "next = \"done\"\n[stations.done]\nterminal = true\n"
	}
	cases := []struct {
		name, origin, settings string
		flows                  map[string]string
	}{
		{"two workflows, no defaults, self declares", "", "name = \"fac\"\n[orchestrator]\nharness = \"claude\"\n[members.self]\n[members.self.commands]\ntest = \"go test ./...\"\n",
			map[string]string{"delivery": flow("delivery", "commands = [\"test\"]\n"), "docs": flow("docs", "")}},
		{"sole workflow, empty self matches origin, app runs", "git@example.com:me/control.git",
			"name = \"fac\"\n[orchestrator]\nharness = \"claude\"\n[members.self]\norigin = \"git@example.com:me/control.git\"\n[members.app]\norigin = \"git@example.com:me/app.git\"\n[members.app.commands]\ntest = \"go test ./...\"\n",
			map[string]string{"delivery": flow("delivery", "commands = [\"test\"]\n")}},
	}
	cases = append(cases, struct {
		name, origin, settings string
		flows                  map[string]string
	}{"mixed: runnable self and a default app, no control origin", "",
		"name = \"fac\"\n[orchestrator]\nharness = \"claude\"\n[members.self]\n[members.self.commands]\ntest = \"go test ./...\"\n[members.app]\ndefault_workflow = \"delivery\"\n[members.app.commands]\ntest = \"npm test\"\n[members.other]\norigin = \"git@example.com:me/other.git\"\n[members.other.commands]\ntest = \"make test\"\n",
		map[string]string{"delivery": flow("delivery", "commands = [\"test\"]\n")}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newClaudeRepo(t)
			if tc.origin != "" {
				c.git("remote", "add", "origin", tc.origin)
			}
			c.satelle(nil, "install", "--harness", "claude")
			writeFile(t, filepath.Join(c.root, ".satelle", "satelle.toml"), tc.settings)
			for name, body := range tc.flows {
				writeFile(t, filepath.Join(c.root, ".satelle", "workflows", name+".toml"), body)
			}
			c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
			c.git("commit", "-q", "-m", "policy")
			if out := c.satelle(nil, "validate"); !strings.Contains(out, "valid:") {
				t.Fatalf("validate: %s", out)
			}
			c.satelle(nil, "policy", "apply", "main")
			if out := c.satelle(nil, "install", "--harness", "claude"); !strings.Contains(out, "Generated permissions") {
				t.Fatalf("install: %s", out)
			}
			data := mustRead(t, filepath.Join(c.root, ".claude", "settings.json"))
			if !strings.Contains(data, "Bash(go test ./...)") {
				t.Fatalf("no rule from the runnable member: %s", data)
			}
			if strings.HasPrefix(tc.name, "mixed") {
				// An ordinary story defaults to self and is placed on delivery.
				story := writeTemp(t, "+++\ntitle = \"mixed\"\n+++\n")
				id := firstLine(c.satelle(nil, "story", "new", story))
				c.satelle(nil, "story", "confirm", id)
				var fr frame.Frame
				if err := json.Unmarshal([]byte(c.satelle(nil, "status", "--json")), &fr); err != nil {
					t.Fatal(err)
				}
				placed := false
				for _, s := range fr.Stories {
					placed = placed || s.ID == id && s.Station == "code"
				}
				if !placed {
					t.Fatalf("the story %s was not placed on delivery: %+v", id, fr.Stories)
				}
				if !strings.Contains(data, "Bash(npm test)") || strings.Contains(data, "make test") {
					t.Fatalf("want both distinct grants and no unrelated one: %s", data)
				}
				for _, cmd := range []string{"go test ./...", "npm test"} {
					out := c.satelle(nil, "doctor", "--command", cmd)
					if !strings.Contains(out, "argv=\""+cmd+"\" would-allow: Bash("+cmd+")") || strings.Contains(out, "argv=\""+cmd+"\" would-prompt") {
						t.Fatalf("doctor verdict for %q: %s", cmd, out)
					}
				}
				if out := c.satelle(nil, "doctor", "--command", "make test"); !strings.Contains(out, "argv=\"make test\" would-prompt") {
					t.Fatalf("the unrelated member's command must prompt: %s", out)
				}
			}
		})
	}
}

// gitEnv isolates Git's user-level configuration, and the XDG data and state, under home, whatever the
// machine sets (HOME, XDG_CONFIG_HOME, a global or system config).
func gitEnv(home string) []string {
	return []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1"}
}
