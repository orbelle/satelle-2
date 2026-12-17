package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Recorded Claude Code hook inputs (testdata/claude) are run through the
// command the installed settings.json registers, so the shim, the binary and
// the ledger are exercised together.
type claudeRepo struct {
	t    *testing.T
	bin  string
	root string
	cfg  map[string]any
}

func newClaudeRepo(t *testing.T) *claudeRepo {
	t.Helper()
	clearSatelleEnv(t)
	dir := testutil.TempDir(t)
	bin := testutil.Executable(dir, "satelle")
	buildSatelle(t, bin)
	root := filepath.Join(dir, "repo")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	c := &claudeRepo{t: t, bin: bin, root: root}
	c.git("init", "-q", "-b", "main")
	if err := writeLocked(filepath.Join(root, "README.md"), []byte("demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.satelle(nil, "init")
	c.git("add", ".")
	c.git("commit", "-q", "-m", "init")
	return c
}

func (c *claudeRepo) git(args ...string) string {
	c.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = c.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (c *claudeRepo) satelle(stdin []byte, args ...string) string {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Stdin = c.root, bytes.NewReader(stdin)
	cmd.Env = cleanEnv(gitEnv(filepath.Dir(c.root))...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		c.t.Fatalf("satelle %v: %v %s", args, err, out)
	}
	return string(out)
}

// shim runs the command settings.json registers for event, with a fixture on
// stdin, as Claude Code does: a shell, CLAUDE_PROJECT_DIR set. It returns stdout
// and fails the test unless the exit status is 0.
func (c *claudeRepo) shim(event, fixture string, env ...string) string {
	c.t.Helper()
	out, err := c.shimRun(event, fixture, env...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

// shimRun is shim that returns its failure instead of failing the test, so
// it may run off the test's goroutine.
func (c *claudeRepo) shimRun(event, fixture string, env ...string) (string, error) {
	b, err := os.ReadFile(filepath.Join("testdata", "claude", fixture))
	if err != nil {
		return "", err
	}
	in := strings.ReplaceAll(string(b), "__CWD__", jsonEscaped(c.root))
	cfg := map[string]any{}
	data, err := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
	if err != nil {
		return "", err
	}
	json.Unmarshal(data, &cfg)
	command := cfg["hooks"].(map[string]any)[event].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Stdin = c.root, strings.NewReader(in)
	cmd.Env = append(os.Environ(), append([]string{"CLAUDE_PROJECT_DIR=" + c.root, "SATELLE_BIN=" + c.bin}, env...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s hook must exit 0, got %v (stderr %s)", event, err, stderr.String())
	}
	return stdout.String(), nil
}

// jsonEscaped returns s as it must appear inside a JSON string literal, so a
// Windows path with backslashes is valid in a fixture.
func jsonEscaped(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

func (c *claudeRepo) events(op string) []factory.Event {
	c.t.Helper()
	s, err := factory.ReadSnapshot(filepath.Join(c.root, ".satelle", "runtime"))
	if err != nil {
		c.t.Fatal(err)
	}
	// Hook observations are in the observation log, the rest in the chain.
	obs, err := s.Observations()
	if err != nil {
		c.t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range obs {
		if e.Operation == op {
			out = append(out, e.Event)
		}
	}
	return out
}

func TestClaudeHookBlankInstallEndToEnd(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	out := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(out, "Blank install") {
		t.Fatalf("install output: %s", out)
	}
	ctx := c.shim("SessionStart", "session_start.json")
	var v struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	if err := json.Unmarshal([]byte(ctx), &v); err != nil || v.HookSpecificOutput.HookEventName != "SessionStart" ||
		!strings.Contains(v.HookSpecificOutput.AdditionalContext, "no workflow yet") {
		t.Fatalf("SessionStart output: %q %v", ctx, err)
	}
	// File tool, Bash and Claude Code Mode (REPL): all allowed, with no decision printed.
	for _, f := range []string{"pre_write.json", "pre_edit_satelle.json", "pre_bash.json", "pre_repl.json"} {
		if out := c.shim("PreToolUse", f); strings.TrimSpace(out) != "" {
			t.Errorf("%s: blank install must print nothing, got %q", f, out)
		}
	}
	if out := c.shim("UserPromptSubmit", "user_prompt_submit.json"); strings.TrimSpace(out) != "" {
		t.Errorf("context was already delivered: %q", out)
	}
	if err := writeLocked(filepath.Join(c.root, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.git("add", "notes.txt")
	c.git("commit", "-q", "-m", "notes")
	c.shim("Stop", "stop.json")
	c.shim("SessionEnd", "session_end.json")
	seen := c.events("session.seen")
	if len(seen) != 1 || !strings.Contains(seen[0].Evidence, `"commits":1`) || !strings.Contains(seen[0].Evidence, "notes.txt") || seen[0].Session != "sess-fixture-1" {
		t.Fatalf("session.seen: %+v", seen)
	}
	if n := len(c.events("would_refuse")); n != 0 {
		t.Fatalf("blank install: %d would_refuse", n)
	}
	// session.seen is in the observation log, not the raw ledger state; a
	// blank install's frame lists the session (sto_dc54c163 AC8).
	if st := c.satelle(nil, "status", "--raw"); strings.Contains(st, "session.seen") {
		t.Fatal("session.seen is in the ledger's chain")
	}
	var fr struct{ Sessions []string }
	if err := json.Unmarshal([]byte(c.satelle(nil, "status", "--json")), &fr); err != nil || len(fr.Sessions) != 1 || fr.Sessions[0] != "sess-fixture-1" {
		t.Fatalf("status does not show the recorded session: %+v %v", fr, err)
	}
	// uninstall leaves the repository as it was
	c.satelle(nil, "uninstall", "--harness", "claude")
	if _, err := os.Stat(filepath.Join(c.root, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("settings.json created by install must be removed by uninstall")
	}
}

func TestClaudeHookFailOpenAndGapRecorded(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	runtime := filepath.Join(c.root, ".satelle", "runtime")
	// 1. The binary cannot be found: allow, and leave a line for the next run.
	if out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN=/nonexistent/satelle"); strings.TrimSpace(out) != "" {
		t.Fatalf("missing binary must print nothing: %q", out)
	}
	if b, _ := os.ReadFile(filepath.Join(runtime, "hook-gaps.log")); !strings.Contains(string(b), "binary not found") {
		t.Fatalf("gap not left: %q", b)
	}
	// 2. The ledger is unreadable: the hook still exits 0, prints nothing, and notes the gap.
	ledgerDB, aside := filepath.Join(runtime, "ledger.db"), t.TempDir()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Rename(ledgerDB+suffix, filepath.Join(aside, "ledger.db"+suffix)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if err := writeLocked(ledgerDB, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := c.shim("SessionStart", "session_start.json"); strings.TrimSpace(out) != "" {
		t.Fatalf("a crashed hook prints nothing: %q", out)
	}
	if b, _ := os.ReadFile(filepath.Join(runtime, "hook-gaps.log")); !strings.Contains(string(b), "SessionStart") {
		t.Fatalf("crash not noted: %q", b)
	}
	// 3. Garbage on stdin.
	cmd := exec.Command(c.bin, "hook", "claude", "PreToolUse")
	cmd.Dir, cmd.Stdin = c.root, strings.NewReader("}{")
	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+c.root)
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("garbage input: %v %q", err, out)
	}
	// 4. The next healthy run records every gap.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(ledgerDB + suffix)
		if err := os.Rename(filepath.Join(aside, "ledger.db"+suffix), ledgerDB+suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "claude", "session_start.json"))
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(c.bin, "hook-v2", "claude", "SessionStart")
	cmd.Dir, cmd.Stdin = c.root, strings.NewReader(strings.ReplaceAll(string(fixture), "__CWD__", jsonEscaped(c.root)))
	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+c.root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("healthy run: %v %q", err, out)
	}
	if n := len(c.events("hook.gap")); n != 3 {
		var left []byte
		if logs, _ := filepath.Glob(filepath.Join(runtime, "hook-gaps.log*")); len(logs) > 0 {
			left, _ = os.ReadFile(logs[0])
		}
		t.Fatalf("want 3 hook.gap events, got %d (left undrained: %q)", n, left)
	}
	// 5. Outside any Satelle repository the hook is silent and succeeds.
	cmd = exec.Command(c.bin, "hook", "claude", "SessionStart")
	cmd.Dir, cmd.Stdin = testutil.TempDir(t), strings.NewReader("{}")
	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR=")
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("no project: %v %q", err, out)
	}
}

func TestClaudeHookRecordsWouldRefuseUnderAppliedPolicy(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n"
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": flow} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(c.root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeLocked(filepath.Join(c.root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "-m", "policy")
	rev := c.git("rev-parse", "HEAD")
	c.satelle(nil, "policy", "apply", "main")
	out := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(out, "claude --settings ") {
		t.Fatalf("install must print the --settings path: %s", out)
	}
	cfg := map[string]any{}
	data, _ := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
	json.Unmarshal(data, &cfg)
	perms := cfg["permissions"].(map[string]any)
	if got := perms["allow"].([]any); len(got) != 1 || got[0] != "Bash(go test ./...)" {
		t.Fatalf("allow derives only from the stations' named commands: %v", got)
	}
	if !strings.Contains(c.shim("SessionStart", "session_start.json"), rev[:12]) {
		t.Fatal("context must name the applied revision")
	}
	// Observe mode: every one of these is allowed (nothing printed).
	for _, f := range []string{"pre_write.json", "pre_edit_satelle.json", "pre_bash.json", "pre_repl.json"} {
		if out := c.shim("PreToolUse", f); strings.TrimSpace(out) != "" {
			t.Errorf("%s: observe mode must not emit a decision: %q", f, out)
		}
	}
	// The write to notes.txt is no-lease (no lease covers the checkout, stage
	// 4) and the edit of satelle.toml is protected-path.
	refuse := c.events("would_refuse")
	if len(refuse) != 2 || !strings.Contains(refuse[0].Evidence, `"rule":"no-lease"`) || !strings.Contains(refuse[1].Evidence, "protected-path") {
		t.Fatalf("would_refuse (file tools only; Bash and REPL are not judged): %+v", refuse)
	}
}

// The applied revision reaches the hooks from the ledger alone: installed on
// a blank repository, the harness has no rules; policy apply records the
// revision and regenerates them, and SessionStart names it, with no
// runtime/applied-policy file anywhere.
func TestPolicyApplyReachesTheClaudeHarness(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	settings := func() map[string]any {
		t.Helper()
		cfg := map[string]any{}
		data, err := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if perms, ok := settings()["permissions"].(map[string]any); ok && len(array(perms["allow"])) != 0 {
		t.Fatalf("blank install generated rules: %v", perms)
	}
	if out := c.shim("SessionStart", "session_start.json"); !strings.Contains(out, "no workflow") {
		t.Fatalf("blank context: %s", out)
	}
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n"
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": flow} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(c.root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeLocked(filepath.Join(c.root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "-m", "policy")
	rev := c.git("rev-parse", "HEAD")
	if out := c.satelle(nil, "policy", "apply", "main"); !strings.Contains(out, "regenerated the claude harness rules from "+rev) {
		t.Fatalf("apply did not regenerate the harness: %s", out)
	}
	if allow := array(settings()["permissions"].(map[string]any)["allow"]); len(allow) != 1 || allow[0] != "Bash(go test ./...)" {
		t.Fatalf("regenerated allow: %v", allow)
	}
	if !strings.Contains(c.shim("SessionStart", "session_start.json"), rev[:12]) {
		t.Fatal("context must name the applied revision")
	}
	if _, err := os.Stat(filepath.Join(c.root, ".satelle", "runtime", "applied-policy")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a sidecar exists: %v", err)
	}
	// A harness that cannot be regenerated never fails the apply.
	if err := writeLocked(filepath.Join(c.root, ".claude", "settings.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(filepath.Join(c.root, "NOTES.md"), []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.git("add", "NOTES.md")
	c.git("commit", "-q", "-m", "next")
	next := c.git("rev-parse", "HEAD")
	if out := c.satelle(nil, "policy", "apply", "main"); !strings.Contains(out, "applied policy "+next) || !strings.Contains(out, "were not regenerated") {
		t.Fatalf("apply with a broken harness: %s", out)
	}
	if s, err := factory.ReadSnapshot(filepath.Join(c.root, ".satelle", "runtime")); err != nil || s.Policy.Revision != next {
		t.Fatalf("applied: %v", err)
	}
}

func array(v any) []any {
	a, _ := v.([]any)
	return a
}

// A Write whose body exceeds the old 4 MiB read limit is judged on its path.
func TestClaudeHookJudgesLargeWrite(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	toml := "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"\"\n"
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": flow} {
		os.MkdirAll(filepath.Dir(filepath.Join(c.root, p)), 0o755)
		if err := writeLocked(filepath.Join(c.root, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "-m", "policy")
	c.satelle(nil, "policy", "apply", "main")
	payload, _ := json.Marshal(map[string]any{"session_id": "big", "cwd": c.root, "hook_event_name": "PreToolUse", "tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(c.root, ".satelle", "satelle.toml"), "content": strings.Repeat("x", 5<<20)}})
	if out := c.satelle(payload, "hook", "claude", "PreToolUse"); strings.TrimSpace(out) != "" {
		t.Fatalf("observe mode prints no decision: %q", out)
	}
	if ev := c.events("would_refuse"); len(ev) != 1 || !strings.Contains(ev[0].Evidence, "protected-path") {
		t.Fatalf("a large write must be judged, not a gap: %+v", ev)
	}
	if gaps := c.events("hook.gap"); len(gaps) != 0 {
		t.Fatalf("unexpected gaps: %+v", gaps)
	}
}

// satelleExit runs satelle and returns its exit status and combined output.
func (c *claudeRepo) satelleExit(args ...string) (int, string) {
	c.t.Helper()
	return c.satelleExitIn(c.root, args...)
}

func (c *claudeRepo) satelleExitIn(dir string, args ...string) (int, string) {
	c.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir = dir
	cmd.Env = cleanEnv(gitEnv(filepath.Dir(c.root))...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}
	if err != nil {
		c.t.Fatal(err)
	}
	return 0, string(out)
}

func (c *claudeRepo) commitPolicy(toml string) {
	c.t.Helper()
	flow := "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations.code]\nrole = \"developer\"\ncommands = [\"test\"]\nnext = \"done\"\n[stations.done]\nterminal = true\n"
	for p, body := range map[string]string{".satelle/satelle.toml": toml, ".satelle/workflows/delivery.toml": flow} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(c.root, p)), 0o755); err != nil {
			c.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(c.root, p), []byte(body), 0o644); err != nil {
			c.t.Fatal(err)
		}
	}
	c.git("add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	c.git("commit", "-q", "--allow-empty", "-m", "policy")
}

// AC3, AC1, AC4 end to end: validate and policy apply refuse to promote the
// claude hooks to enforce without observe evidence, naming each shortfall;
// with the evidence the revision applies, the installed shim prints a deny
// with the rule and guidance and the ledger records refused; and a missing,
// crashing or stalled binary still allows and leaves a gap line.
func TestClaudeHookEnforceEndToEnd(t *testing.T) {
	c := newClaudeRepo(t)
	const base = "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n"
	c.commitPolicy(base)
	c.satelle(nil, "policy", "apply", "main")
	c.satelle(nil, "install", "--harness", "claude")
	c.commitPolicy(base + "[hooks.claude]\nmode = \"enforce\"\n")
	code, out := c.satelleExit("validate")
	if code != 2 || !strings.Contains(out, "hook-promotion") || !strings.Contains(out, "0 runs recorded, at least 10 needed") || !strings.Contains(out, "runs cover 0 items, at least 3 needed") {
		t.Fatalf("validate without evidence: exit %d %s", code, out)
	}
	if code, out := c.satelleExit("policy", "apply", "main"); code != 2 || !strings.Contains(out, "hook-promotion") {
		t.Fatalf("apply without evidence: exit %d %s", code, out)
	}
	// A linked worktree of the control repository (a detached check worktree,
	// as gate.Detached makes) has .satelle/ but no runtime: validate reads the
	// control repository's ledger for the evidence.
	linked := filepath.Join(filepath.Dir(c.root), "linked")
	c.git("worktree", "add", "--quiet", "--detach", linked, "HEAD")
	if _, err := os.Stat(filepath.Join(linked, ".satelle", "runtime")); !os.IsNotExist(err) {
		t.Fatalf("the linked worktree must have no ledger of its own: %v", err)
	}
	if code, out := c.satelleExitIn(linked, "validate"); code != 2 || !strings.Contains(out, "0 runs recorded") {
		t.Fatalf("validate in a linked worktree without evidence: exit %d %s", code, out)
	}

	// Seed observe evidence: 10 claude runs over 3 stories, every would-refuse classified.
	runtime := filepath.Join(c.root, ".satelle", "runtime")
	f, err := factory.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	owner := ""
	for name, p := range s.Authority {
		if p.Person {
			owner = name
		}
	}
	for i := range 3 {
		r, err := f.NewStory(owner, factory.StoryFile{Title: "evidence " + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		for range 4 {
			if _, err := f.Observe(factory.OpHookRun, r.ID, map[string]any{"harness": "claude", "checks": []string{"protected-path"}}, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, e := range c.events(factory.OpWouldRefuse) {
		if err := f.Classify(owner, e.Sequence, "tp"); err != nil {
			t.Fatal(err)
		}
	}
	if code, out := c.satelleExit("validate"); code != 0 {
		t.Fatalf("validate with evidence: exit %d %s", code, out)
	}
	if code, out := c.satelleExitIn(linked, "validate"); code != 0 {
		t.Fatalf("validate in a linked worktree with the control ledger's evidence: exit %d %s", code, out)
	}
	c.satelle(nil, "policy", "apply", "main")

	// AC1 through the installed shim and the real binary.
	out = c.shim("PreToolUse", "pre_write.json")
	var v struct {
		HookSpecificOutput struct{ PermissionDecision, PermissionDecisionReason string }
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.HookSpecificOutput.PermissionDecision != "deny" ||
		!strings.Contains(v.HookSpecificOutput.PermissionDecisionReason, "rule no-lease") ||
		!strings.Contains(v.HookSpecificOutput.PermissionDecisionReason, "notes.txt") ||
		!strings.Contains(v.HookSpecificOutput.PermissionDecisionReason, "satelle open ITEM") {
		t.Fatalf("enforce deny: %q %v", out, err)
	}
	if ev := c.events(factory.OpRefused); len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"rule":"no-lease"`) {
		t.Fatalf("refused: %+v", ev)
	}
	if out := c.shim("PreToolUse", "pre_bash.json"); strings.TrimSpace(out) != "" {
		t.Fatalf("Bash is not judged: %q", out)
	}

	// AC4: a hook never blocks by failing, in enforce too.
	gaps := filepath.Join(runtime, "hook-gaps.log")
	if out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN=/nonexistent/satelle"); strings.TrimSpace(out) != "" {
		t.Fatalf("missing binary must allow: %q", out)
	}
	if b, _ := os.ReadFile(gaps); !strings.Contains(string(b), "binary not found") {
		t.Fatalf("missing binary gap: %q", b)
	}
	if goruntime.GOOS == "windows" {
		return // the fake binaries below are shell scripts
	}
	deny := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"x"}}`
	fakes := testutil.TempDir(t)
	crash := filepath.Join(fakes, "crash")
	stall := filepath.Join(fakes, "stall")
	for p, body := range map[string]string{crash: "#!/bin/sh\necho '" + deny + "'\nexit 3\n", stall: "#!/bin/sh\necho '" + deny + "'\nexec sleep 30\n"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+crash); strings.TrimSpace(out) != "" {
		t.Fatalf("a crashed hook's output is discarded (allow): %q", out)
	}
	// The shim bounds the run with timeout -k 1 8; a stand-in timeout cuts
	// that to one second so the test does not wait the full budget.
	real, err := exec.LookPath("timeout")
	if err != nil {
		t.Log("no timeout utility: the stalled-binary case is unbounded by the shim and not run")
		return
	}
	short := filepath.Join(fakes, "timeout")
	if err := os.WriteFile(short, []byte("#!/bin/sh\nshift 3\nexec "+real+" -k 1 1 \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := c.shim("PreToolUse", "pre_write.json", "SATELLE_BIN="+stall, "PATH="+fakes+string(os.PathListSeparator)+os.Getenv("PATH")); strings.TrimSpace(out) != "" {
		t.Fatalf("a stalled hook's output is discarded (allow): %q", out)
	}
	b, _ := os.ReadFile(gaps)
	if n := strings.Count(string(b), "failed (exit"); n != 2 {
		t.Fatalf("crash and timeout gaps: %q", b)
	}
	// The next healthy run records them as hook.gap.
	c.shim("SessionStart", "session_start.json")
	if n := len(c.events(factory.OpHookGap)); n != 3 {
		t.Fatalf("hook.gap events: %d", n)
	}
}

func TestAC8FakeHarnessFileToolWritesAreContainedToTheBoundary(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	c.commitPolicy("name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:me/demo.git\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n")
	c.satelle(nil, "policy", "apply", "main")
	installed := c.satelle(nil, "install", "--harness", "claude")
	if !strings.Contains(installed, "claude --settings ") {
		t.Fatalf("install: %s", installed)
	}
	if text := c.shim("SessionStart", "session_start.json"); !strings.Contains(text, "Factory boundary: ") || !strings.Contains(text, "Shell containment") {
		t.Fatalf("session start context: %s", text)
	}
	if out := c.shim("PreToolUse", "pre_write.json"); strings.TrimSpace(out) != "" {
		t.Fatalf("a write inside the boundary gets no decision in observe mode: %q", out)
	}
	var v struct {
		HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
	}
	out := c.shim("PreToolUse", "pre_write_outside.json")
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.HookSpecificOutput.PermissionDecision != "deny" ||
		!strings.Contains(v.HookSpecificOutput.PermissionDecisionReason, "rule outside-factory") ||
		!strings.Contains(v.HookSpecificOutput.PermissionDecisionReason, "outside-factory/clone/x.go") {
		t.Fatalf("a write outside the boundary is denied in observe mode: %q %v", out, err)
	}
	for _, f := range []string{"pre_read_outside.json", "pre_bash_readonly.json", "pre_bash.json"} {
		if out := c.shim("PreToolUse", f); strings.TrimSpace(out) != "" {
			t.Errorf("%s: reads and shell text are never refused by the hook: %q", f, out)
		}
	}
	refused := c.events("refused")
	if len(refused) != 1 || !strings.Contains(refused[0].Evidence, `"rule":"outside-factory"`) || !strings.Contains(refused[0].Evidence, `"boundary":[`) {
		t.Fatalf("refused: %+v", refused)
	}
	if n := len(c.events("would_refuse")); n != 1 {
		t.Fatalf("the inside write is the only would_refuse (no-lease): %d", n)
	}
	cfg := map[string]any{}
	data, _ := os.ReadFile(filepath.Join(c.root, ".claude", "settings.json"))
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	sb, _ := cfg["sandbox"].(map[string]any)
	if sb["enabled"] != true || sb["allowUnsandboxedCommands"] != false {
		t.Fatalf("the committed settings confine shell writes: %v", cfg["sandbox"])
	}
	path, _, _ := strings.Cut(installed[strings.Index(installed, "claude --settings ")+len("claude --settings "):], "\n")
	var launch struct {
		Sandbox struct {
			AllowUnsandboxedCommands bool
			Filesystem               struct{ AllowWrite []string }
		}
	}
	data, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil || json.Unmarshal(data, &launch) != nil {
		t.Fatalf("launch settings %q: %v", path, err)
	}
	root, _ := filepath.EvalSymlinks(c.root)
	if w := launch.Sandbox.Filesystem.AllowWrite; launch.Sandbox.AllowUnsandboxedCommands || len(w) != 2 || w[0] != "/"+root || w[1] != "/"+filepath.Join(root, ".satelle", "runtime") {
		t.Fatalf("the launch sandbox writes only inside the boundary: %+v", launch.Sandbox)
	}
}

func TestAC6SessionOutsideEveryFactoryIsNeitherRefusedNorRecorded(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	c.satelle(nil, "install", "--harness", "claude")
	outside := testutil.TempDir(t)
	before, _ := os.ReadDir(outside)
	for _, event := range []string{"SessionStart", "PreToolUse"} {
		in := fmt.Sprintf(`{"session_id":"host-setup","cwd":%q,"hook_event_name":%q,"tool_name":"Write","tool_input":{"file_path":%q}}`,
			outside, event, filepath.Join(c.root, "README.md"))
		cmd := exec.Command(c.bin, "hook-v2", "claude", event)
		cmd.Dir, cmd.Stdin = outside, strings.NewReader(in)
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR=")
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Fatalf("%s outside every factory: %v %q", event, err, out)
		}
	}
	if after, _ := os.ReadDir(outside); len(after) != len(before) {
		t.Fatalf("a session outside every factory leaves nothing behind: %v", after)
	}
	if n := len(c.events("refused")) + len(c.events("session.seen")); n != 0 {
		t.Fatalf("nothing is recorded in the factory: %d", n)
	}
}
