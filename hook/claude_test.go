package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

type repo struct {
	t       *testing.T
	root    string
	project string
	rev     string
	env     Env
	now     time.Time
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo is a blank install: a git repository with .satelle/ and a ledger.
func newRepo(t *testing.T) *repo {
	t.Helper()
	root := testutil.TempDir(t)
	gitRun(t, root, "init", "-q", "-b", "main")
	project := filepath.Join(root, ".satelle")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := factory.InitOwned(filepath.Join(project, "runtime"), "demo", factory.Owner{Name: "bob", OSUser: "bob"}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".gitignore"), ".satelle/runtime/\n")
	write(t, filepath.Join(root, "README.md"), "demo\n")
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-q", "-m", "init")
	r := &repo{t: t, root: root, project: project, now: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	r.env = Env{Root: root, Project: project, Host: "testhost", Harness: "claude",
		Applied: func() (string, error) { return r.rev, nil }, Now: func() time.Time { return r.now }}
	return r
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *repo) signIn(person string) {
	r.env.SignedIn = func(*replica.Store) (string, error) {
		if person == "" {
			return "", errors.New("no person is mapped to this machine's user")
		}
		return person, nil
	}
}

// apply commits a policy and makes it the applied revision.
func (r *repo) apply() {
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), `name = "demo"
mode = "observe"
[members.self]
origin = ""
[members.self.commands]
test = "go test ./..."
`)
	write(r.t, filepath.Join(r.root, ".satelle", "workflows", "delivery.toml"), `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"
[stations.code]
role = "developer"
agent = "claude"
worktree = true
scope.write = ["src/**", "*.md"]
scope.deny = ["src/secret/**"]
commands = ["test"]
next = "done"
[stations.done]
terminal = true
`)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml", ".satelle/workflows")
	gitRun(r.t, r.root, "commit", "-q", "-m", "policy")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func (r *repo) in(event, session string, extra map[string]any) []byte {
	m := map[string]any{"session_id": session, "cwd": r.root, "hook_event_name": event, "transcript_path": "/x", "permission_mode": "default"}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

func (r *repo) run(event, session string, extra map[string]any) []byte {
	r.t.Helper()
	out, err := Handle(r.env, event, r.in(event, session, extra))
	if err != nil {
		r.t.Fatalf("%s: %v", event, err)
	}
	return out
}

func (r *repo) events(op string) []factory.Event {
	r.t.Helper()
	s, err := factory.ReadSnapshot(filepath.Join(r.project, "runtime"))
	if err != nil {
		r.t.Fatal(err)
	}
	// Hook observations are in the observation log, the rest in the chain.
	obs, err := s.Observations()
	if err != nil {
		r.t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range obs {
		if e.Operation == op {
			out = append(out, e.Event)
		}
	}
	return out
}

func context(t *testing.T, out []byte, event string) string {
	t.Helper()
	var v struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	if err := json.Unmarshal(out, &v); err != nil || v.HookSpecificOutput.HookEventName != event {
		t.Fatalf("not a %s output: %s (%v)", event, out, err)
	}
	return v.HookSpecificOutput.AdditionalContext
}

func TestBlankInstallContextAndAllow(t *testing.T) {
	r := newRepo(t)
	text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	for _, want := range []string{"no workflow yet", "observe mode", "blank install", "bound to no story"} {
		if !strings.Contains(text, want) {
			t.Errorf("context lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "pack list") {
		t.Errorf("context names a command that is not built:\n%s", text)
	}
	if n := strings.Count(text, "\n"); n > 20 {
		t.Errorf("context is %d lines, want about 20", n)
	}
	for _, tool := range []struct {
		name  string
		input map[string]any
	}{
		{"Write", map[string]any{"file_path": filepath.Join(r.root, "a.txt"), "content": "x"}},
		{"Write", map[string]any{"file_path": filepath.Join(r.root, ".satelle", "satelle.toml")}},
		{"Bash", map[string]any{"command": "rm -rf /"}},
		{"REPL", map[string]any{"code": "await tools.Bash({command:'git push --force'})"}},
	} {
		if out := r.run("PreToolUse", "s1", map[string]any{"tool_name": tool.name, "tool_input": tool.input}); len(out) != 0 {
			t.Errorf("%s: blank install must emit no decision (not even allow), got %s", tool.name, out)
		}
	}
	if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
		t.Fatalf("blank install refuses nothing, so would_refuse must be empty, got %d", n)
	}
}

func TestPromptContextOnlyWhenNeeded(t *testing.T) {
	r := newRepo(t)
	if out := r.run("UserPromptSubmit", "s1", map[string]any{"prompt": "hi"}); len(out) == 0 {
		t.Fatal("a session whose SessionStart never delivered context gets it at the first prompt")
	}
	if out := r.run("UserPromptSubmit", "s1", map[string]any{"prompt": "again"}); len(out) != 0 {
		t.Fatalf("no new information, no context: %s", out)
	}
	// A story bound to the session (its first hook event from the leased
	// worktree binds it, stage 4) is announced once, when it appears.
	r.apply()
	w := r.lease()
	text := context(t, r.runIn(w.Worktree, "UserPromptSubmit", "s1", nil), "UserPromptSubmit")
	if !strings.Contains(text, "bound to story "+w.Item) || !strings.Contains(text, "leased ") {
		t.Fatalf("bound story missing from context: %s", text)
	}
	if out := r.runIn(w.Worktree, "UserPromptSubmit", "s1", nil); len(out) != 0 {
		t.Fatalf("story announced twice: %s", out)
	}
}

func TestSessionSeenOncePerSession(t *testing.T) {
	r := newRepo(t)
	r.run("SessionStart", "s1", map[string]any{"source": "startup"})
	write(t, filepath.Join(r.root, "a.txt"), "a")
	gitRun(t, r.root, "add", "a.txt")
	gitRun(t, r.root, "commit", "-q", "-m", "a")
	write(t, filepath.Join(r.root, "b.txt"), "b") // uncommitted
	r.run("Stop", "s1", map[string]any{"stop_hook_active": false})
	if n := len(r.events(factory.OpSessionSeen)); n != 0 {
		t.Fatalf("Stop fires every turn and must not record the session, got %d", n)
	}
	r.run("Stop", "s1", nil)
	r.run("SessionEnd", "s1", map[string]any{"reason": "other"})
	r.run("SessionEnd", "s1", nil)
	r.run("SessionStart", "s1", map[string]any{"source": "resume"})
	ev := r.events(factory.OpSessionSeen)
	if len(ev) != 1 {
		t.Fatalf("want exactly one session.seen, got %d", len(ev))
	}
	var got struct {
		Harness, Session, Host, Ended string
		StartHead                     string `json:"start_head"`
		EndHead                       string `json:"end_head"`
		Commits                       int
		FilesChanged                  int `json:"files_changed"`
		Files                         []string
	}
	json.Unmarshal([]byte(ev[0].Evidence), &got)
	head := gitRun(t, r.root, "rev-parse", "HEAD")
	if got.Harness != "claude" || got.Session != "s1" || got.Host != "testhost" || got.EndHead != head ||
		got.StartHead == head || got.Commits != 1 || got.FilesChanged != 2 || strings.Join(got.Files, ",") != "a.txt,b.txt" || got.Ended != "session-end" {
		t.Fatalf("session.seen evidence: %s", ev[0].Evidence)
	}
	if ev[0].Actor != "satelle" || ev[0].ActorKind != "satelle" || ev[0].Session != "s1" || ev[0].Host != "testhost" {
		t.Fatalf("attribution: %+v", ev[0])
	}
	// sto_dc54c163 AC8: the session end reported twice is one line of the
	// observation log, deduplicated there, and no chain event; the
	// snapshot counts it.
	s, err := factory.ReadSnapshot(filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := s.ObservationLines()
	if err != nil || len(lines) != 1 || lines[0].Op != factory.OpSessionSeen {
		t.Fatalf("observation log: %+v %v", lines, err)
	}
	for _, e := range s.Events {
		if e.Operation == factory.OpSessionSeen {
			t.Fatalf("session.seen in the chain: %+v", e)
		}
	}
	if n, _ := s.SessionsRecorded(); n != 1 {
		t.Fatalf("sessions recorded: %d", n)
	}
}

func TestSilentSessionIsSweptAsGap(t *testing.T) {
	r := newRepo(t)
	r.run("SessionStart", "old", nil)
	r.run("Stop", "old", nil)
	r.now = r.now.Add(gapAfter / 2)
	r.run("SessionStart", "other", nil)
	if n := len(r.events(factory.OpSessionSeen)); n != 0 {
		t.Fatalf("a recent session is not a gap: %d", n)
	}
	r.now = r.now.Add(gapAfter + time.Hour)
	r.run("SessionStart", "third", nil)
	ev := r.events(factory.OpSessionSeen)
	if len(ev) != 2 || !strings.Contains(ev[0].Evidence, "no session end seen") || ev[0].Session == "third" {
		t.Fatalf("expected the two silent sessions recorded as gaps: %+v", ev)
	}
}

func TestFailuresAreErrorsNeverDecisions(t *testing.T) {
	r := newRepo(t)
	if _, err := Handle(r.env, "SessionStart", []byte("not json")); err == nil {
		t.Fatal("garbage input must be an error for the caller to record")
	}
	if _, err := Handle(r.env, "PreToolUse", r.in("SessionStart", "s", nil)); err == nil {
		t.Fatal("event mismatch must be an error")
	}
	if _, err := Handle(r.env, "SessionStart", []byte(`{"cwd":"/x"}`)); err == nil {
		t.Fatal("missing session id")
	}
	os.WriteFile(filepath.Join(r.project, "runtime", "state.json"), []byte("{broken"), 0o600)
	if out, err := Handle(r.env, "PreToolUse", r.in("PreToolUse", "s", map[string]any{"tool_name": "Write"})); err == nil || len(out) != 0 {
		t.Fatalf("an unreadable ledger is an error with no output (allow): %s %v", out, err)
	}
}

func TestGapLogIsRecordedByNextRun(t *testing.T) {
	r := newRepo(t)
	AppendGap(filepath.Join(r.project, "runtime"), "PreToolUse", os.ErrPermission)
	write(t, filepath.Join(r.project, "runtime", "hook-gaps.log"), mustRead(t, filepath.Join(r.project, "runtime", "hook-gaps.log"))+"2026-12-15T09:00:00Z\tSessionStart: satelle binary not found\n")
	r.run("SessionStart", "s1", nil)
	ev := r.events(factory.OpHookGap)
	if len(ev) != 2 || !strings.Contains(ev[0].Evidence, "PreToolUse") || !strings.Contains(ev[1].Evidence, "binary not found") {
		t.Fatalf("hook.gap events: %+v", ev)
	}
	if _, err := os.Stat(filepath.Join(r.project, "runtime", "hook-gaps.log")); !os.IsNotExist(err) {
		t.Fatal("gap log must be consumed")
	}
	r.run("SessionStart", "s2", nil)
	if len(r.events(factory.OpHookGap)) != 2 {
		t.Fatal("a gap is recorded once")
	}
}

func mustRead(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWouldRefuseUnderAppliedPolicyAlwaysAllows(t *testing.T) {
	r := newRepo(t)
	r.apply()
	text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	if !strings.Contains(text, "applied policy revision "+r.rev[:12]) || !strings.Contains(text, "Policy: revision "+r.rev[:12]+", mode observe.") || strings.Contains(text, "blank install") {
		t.Fatalf("applied policy context:\n%s", text)
	}
	outside := filepath.Join(filepath.Dir(r.root), "elsewhere.txt")
	member := filepath.Join(filepath.Dir(r.root), "member")
	write(t, filepath.Join(r.root, ".satelle", "members.local.toml"), fmt.Sprintf("[members.other]\ncheckout = %q\n", member))
	cases := []struct {
		name, tool string
		input      map[string]any
		rule       string
	}{
		// No lease covers the checkout (stage 4): an ordinary edit is what
		// enforce would refuse as no-lease, so observe records it and allows.
		{"unbound write", "Write", map[string]any{"file_path": filepath.Join(r.root, "src", "a.go")}, "no-lease"},
		{"relative path", "Edit", map[string]any{"file_path": "src/a.go"}, "no-lease"},
		{"notebook", "NotebookEdit", map[string]any{"notebook_path": filepath.Join(r.root, "n.ipynb")}, "no-lease"},
		{"process file", "Edit", map[string]any{"file_path": filepath.Join(r.root, ".satelle", "satelle.toml")}, "protected-path"},
		{"wiring", "Write", map[string]any{"file_path": filepath.Join(r.root, ".claude", "settings.json")}, "protected-path"},
		{"git metadata", "Write", map[string]any{"file_path": filepath.Join(r.root, ".git", "config")}, "protected-path"},
		{"member checkout", "Write", map[string]any{"file_path": filepath.Join(member, "a.go")}, "outside-checkout"},
		{"dotdot", "Write", map[string]any{"file_path": filepath.Join(r.root, "..", "member", "x")}, "outside-checkout"},
	}
	for _, tc := range cases {
		out := r.run("PreToolUse", "s1", map[string]any{"tool_name": tc.tool, "tool_input": tc.input})
		if len(out) != 0 {
			t.Errorf("%s: observe mode must allow with no decision, got %s", tc.name, out)
		}
	}
	ev := r.events(factory.OpWouldRefuse)
	var want []struct{ name, rule string }
	for _, tc := range cases {
		if tc.rule != "" {
			want = append(want, struct{ name, rule string }{tc.name, tc.rule})
		}
	}
	if len(ev) != len(want) {
		t.Fatalf("want %d would_refuse events, got %d: %+v", len(want), len(ev), ev)
	}
	for i, w := range want {
		if !strings.Contains(ev[i].Evidence, `"rule":"`+w.rule+`"`) || !strings.Contains(ev[i].Evidence, `"mode":"observe"`) || ev[i].Actor != "satelle" {
			t.Errorf("%s: evidence %s", w.name, ev[i].Evidence)
		}
	}
	// Bash and Code Mode inputs carry no decidable path: nothing is recorded.
	before := len(r.events(factory.OpWouldRefuse))
	for _, tc := range []struct {
		tool  string
		input map[string]any
	}{
		{"Bash", map[string]any{"command": "git push --force origin main; echo x > " + outside}},
		{"REPL", map[string]any{"code": "require('fs').writeFileSync('" + outside + "','x')"}},
		{"Read", map[string]any{"file_path": outside}},
	} {
		if out := r.run("PreToolUse", "s1", map[string]any{"tool_name": tc.tool, "tool_input": tc.input}); len(out) != 0 {
			t.Errorf("%s emitted %s", tc.tool, out)
		}
	}
	if len(r.events(factory.OpWouldRefuse)) != before {
		t.Fatal("Bash and REPL must not be judged: the hook cannot see the paths they write")
	}
}

// A story worktree leased to a person (satelle open) binds the session of
// the first hook event from it; that session's in-scope writes are not
// refused, its out-of-scope writes are recorded as outside-scope, and a
// second session's writes there as unbound-session (SPEC 8.2, 9.1).
func TestBoundSessionWritesInsideScopeAreNotRefused(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	s := r.state()
	if it := s.Items[w.Item]; it.Lease.Session != "s1" {
		t.Fatalf("first hook event did not bind: %+v", it.Lease)
	}
	if b := s.BoundStory("s1"); b == nil || b.ID != w.Item {
		t.Fatal("bound story")
	}
	write := func(session, path string) {
		r.runIn(w.Worktree, "PreToolUse", session, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": filepath.Join(w.Worktree, path)}})
	}
	write("s1", "src/a.go")
	if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
		t.Fatalf("an in-scope write of the bound session was recorded: %d", n)
	}
	write("s1", "main.go")
	write("s2", "src/a.go")
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != 2 || !strings.Contains(ev[0].Evidence, `"rule":"outside-scope"`) || !strings.Contains(ev[1].Evidence, `"rule":"unbound-session"`) ||
		ev[0].Subject != w.Item || ev[1].Subject != w.Item {
		t.Fatalf("would_refuse: %+v", ev)
	}
	if ctx := context(t, r.runIn(w.Worktree, "SessionStart", "s2", nil), "SessionStart"); !strings.Contains(ctx, "bound to another session (s1)") {
		t.Fatalf("second session context: %s", ctx)
	}
	if ctx := context(t, r.runIn(w.Worktree, "SessionStart", "s1", nil), "SessionStart"); !strings.Contains(ctx, "bound to story "+w.Item) || !strings.Contains(ctx, "satelle done") {
		t.Fatalf("bound context: %s", ctx)
	}
	// The lease lapses: writes are recorded as no-lease.
	r.now = r.now.Add((factory.LeaseSeconds + 1) * time.Second)
	write("s1", "src/b.go")
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 3 || !strings.Contains(ev[2].Evidence, `"rule":"no-lease"`) {
		t.Fatalf("lapsed: %+v", ev)
	}
}

func TestDecideScope(t *testing.T) {
	r := newRepo(t)
	r.apply()
	h := &handler{Env: r.env}
	p := h.policy().p
	it := &factory.Item{ID: "sto_00000000", Kind: "story", Workflow: "delivery", Station: "code"}
	for path, want := range map[string]string{
		"src/a.go": "", "README.md": "", "src/secret/k.go": "outside-scope", "docs/a.md": "outside-scope", "main.go": "outside-scope"} {
		got := Decide(r.root, r.root, filepath.Join(r.root, path), Bound{Item: it}, p)
		switch {
		case want == "" && got != nil, want != "" && (got == nil || got.Rule != want):
			t.Errorf("%s: got %+v, want %q", path, got, want)
		}
	}
}

func TestUnreadablePolicyAllowsAndSaysSo(t *testing.T) {
	r := newRepo(t)
	r.rev = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	if !strings.Contains(text, "could not be read") || !strings.Contains(text, "allows everything") {
		t.Fatalf("context: %s", text)
	}
	if _, err := Handle(r.env, "PreToolUse", r.in("PreToolUse", "s1", map[string]any{"tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(r.root, "x")}})); err == nil {
		t.Fatal("an unreadable policy is a gap the caller records")
	}
}

func TestLeftoverGapLogIsDrainedFirst(t *testing.T) {
	r := newRepo(t)
	rt := filepath.Join(r.project, "runtime")
	write(t, filepath.Join(rt, "hook-gaps.log.taking"), "2026-12-15T08:00:00Z\told one\n2026-12-15T08:01:00Z\told two\n")
	write(t, filepath.Join(rt, "hook-gaps.log"), "2026-12-15T09:00:00Z\tnew one\n")
	r.run("SessionStart", "s1", nil)
	ev := r.events(factory.OpHookGap)
	if len(ev) != 3 || !strings.Contains(ev[0].Evidence, "old one") || !strings.Contains(ev[1].Evidence, "old two") || !strings.Contains(ev[2].Evidence, "new one") {
		t.Fatalf("leftover lines must be recorded as hook.gap, oldest first: %+v", ev)
	}
	if left, _ := filepath.Glob(filepath.Join(rt, "hook-gaps.log*")); len(left) != 0 {
		t.Fatalf("drained files remain: %v", left)
	}
}

// Under the drain lock, claim files already present are a dead drain's and
// are drained in place; the live log's claim never takes another file's name
// (pid reuse once dropped a leftover named like this process's claim).
func TestGapDrainNeverOverwritesAClaim(t *testing.T) {
	r := newRepo(t)
	rt := filepath.Join(r.project, "runtime")
	live := filepath.Join(rt, "hook-gaps.log")
	write(t, live+".1.0.taking", "2026-12-15T07:00:00Z\tother pid\n")
	write(t, fmt.Sprintf("%s.%d.0.taking", live, os.Getpid()), "2026-12-15T08:00:00Z\tthis pid\n")
	write(t, fmt.Sprintf("%s.%d.0%s", live, os.Getpid(), claimSuffix), "2026-12-15T08:30:00Z\tdead drain\n")
	write(t, live, "2026-12-15T09:00:00Z\tlive\n")
	r.run("SessionStart", "s1", nil)
	var got []string
	for _, e := range r.events(factory.OpHookGap) {
		for _, want := range []string{"other pid", "this pid", "dead drain", "live"} {
			if strings.Contains(e.Evidence, want) {
				got = append(got, want)
			}
		}
	}
	if len(got) != 4 || got[3] != "live" {
		t.Fatalf("each line once, the live log after every leftover: %v", got)
	}
	sort.Strings(got[:3])
	if strings.Join(got[:3], ",") != "dead drain,other pid,this pid" {
		t.Fatalf("each leftover once: %v", got)
	}
	if left, _ := filepath.Glob(live + "*"); len(left) != 0 {
		t.Fatalf("drained files remain: %v", left)
	}
}

func TestGapLinesSurviveALedgerFailure(t *testing.T) {
	r := newRepo(t)
	rt := filepath.Join(r.project, "runtime")
	write(t, filepath.Join(rt, "hook-gaps.log"), "2026-12-15T09:00:00Z\tone\n2026-12-15T09:01:00Z\ttwo\n")
	write(t, filepath.Join(rt, "hook-gaps.log.7.0.taking"), "2026-12-15T08:00:00Z\tleftover\n")
	f, err := factory.Open(rt)
	if err != nil {
		t.Fatal(err)
	}
	// hook.gap goes to the observation log (sto_dc54c163): a file where its
	// directory should be makes every append fail.
	os.WriteFile(filepath.Join(rt, "observations"), []byte("not a directory"), 0o600)
	h := &handler{Env: r.env, in: Input{SessionID: "s"}, f: &replica.Store{Local: f}}
	h.recordGaps()
	if got := mustRead(t, filepath.Join(rt, "hook-gaps.log")); !strings.Contains(got, "one") || !strings.Contains(got, "two") || !strings.Contains(got, "leftover") {
		t.Fatalf("unrecorded lines must go back to the live log, got %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(rt, "hook-gaps.log.*")); len(left) != 0 {
		t.Fatalf("claimed files remain: %v", left)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestLargeWriteIsJudgedOnItsPath(t *testing.T) {
	r := newRepo(t)
	r.apply()
	path := filepath.Join(r.root, ".satelle", "satelle.toml")
	whole := r.in("PreToolUse", "s1", map[string]any{"tool_name": "Write",
		"tool_input": map[string]any{"file_path": path, "content": strings.Repeat("x", 6<<20)}})
	// A payload cut off by a size limit is not valid JSON; the path is in its head.
	// Claude lists file_path before the body; build that order by hand.
	head := `{"session_id":"s1","cwd":` + jsonString(r.root) + `,"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":` + jsonString(path) + `,"content":"`
	truncated := []byte(head + strings.Repeat("x", 4<<20))
	for name, payload := range map[string][]byte{"whole": whole, "truncated": truncated} {
		before := len(r.events(factory.OpWouldRefuse))
		out, err := Handle(r.env, "PreToolUse", payload)
		if err != nil || len(out) != 0 {
			t.Fatalf("%s: observe mode records and prints no decision: %s %v", name, out, err)
		}
		ev := r.events(factory.OpWouldRefuse)
		if len(ev) != before+1 || !strings.Contains(ev[len(ev)-1].Evidence, "protected-path") {
			t.Fatalf("%s: want a protected-path would_refuse, got %+v", name, ev)
		}
	}
	// Garbage, and a truncated payload for a tool that is not judged, stay gaps.
	if _, err := Handle(r.env, "PreToolUse", []byte(`{"session_id":"s1","tool_name":"Bash","tool_input":{"command":"xxxx`)); err == nil {
		t.Fatal("an unreadable Bash payload is a gap")
	}
}

func TestSymlinkInsideCheckoutPointingOutsideIsOutsideCheckout(t *testing.T) {
	r := newRepo(t)
	r.apply()
	elsewhere := testutil.TempDir(t)
	if err := os.Symlink(elsewhere, filepath.Join(r.root, "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.MkdirAll(filepath.Join(r.root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(r.root, "sub", "link")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	// Not cleaned: ".." after the link steps up from where the link points.
	dotdot := filepath.Join(r.root, "sub", "link") + sep + ".." + sep + "secret.txt"
	for _, p := range []string{filepath.Join(r.root, "link", "new.txt"), filepath.Join(r.root, "link", "sub", "deep.txt"), dotdot} {
		got := Decide(r.root, r.root, p, Bound{}, r.policyOrFail())
		if got == nil || got.Rule != "outside-checkout" {
			t.Errorf("%s: got %+v, want outside-checkout", p, got)
		}
	}
	for _, p := range []string{filepath.Join(r.root, "real", "x.txt"), filepath.Join(r.root, "sub") + sep + "missing" + sep + ".." + sep + "x.txt"} {
		// Inside the checkout: only the lease rule (no-lease, nothing bound) applies.
		if got := Decide(r.root, r.root, p, Bound{}, r.policyOrFail()); got == nil || got.Rule != "no-lease" {
			t.Errorf("%s: an ordinary path is not outside the checkout: %+v", p, got)
		}
	}
}

func (r *repo) policyOrFail() *policy.Policy {
	p := (&handler{Env: r.env}).policy().p
	if p == nil {
		r.t.Fatal("no applied policy")
	}
	return p
}

func TestParallelStopAndSessionEndKeepOneRecord(t *testing.T) {
	r := newRepo(t)
	r.run("SessionStart", "s1", nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		ev := "Stop"
		if i%2 == 1 {
			ev = "SessionEnd"
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Handle(r.env, ev, r.in(ev, "s1", nil)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := len(r.events(factory.OpSessionSeen)); n != 1 {
		t.Fatalf("want one session.seen, got %d", n)
	}
	var s session
	if err := json.Unmarshal([]byte(mustRead(t, (&handler{Env: r.env}).sessionPath("s1"))), &s); err != nil || !s.Recorded {
		t.Fatalf("Recorded flag lost: %+v %v", s, err)
	}
}

func TestAC3AC4SessionRecordNamesTheOrchestratorTheSignedInPersonAuthorised(t *testing.T) {
	r := newRepo(t)
	r.apply()
	f, err := factory.Open(filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Person: true, Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"SATELLE_PRINCIPAL": "orc", "SATELLE_ROLE": "orchestrator"}
	r.env.Getenv = func(k string) string { return vars[k] }
	for _, c := range []struct{ signedIn, session, want, record string }{
		{"", "s-none", "No person with role owner or operator is signed in on this machine (no person is mapped), so this session's orchestrator commands are refused", ""},
		{"dev", "s-dev", "No person with role owner or operator is signed in on this machine (dev is signed in with neither role), so this session's orchestrator commands are refused and it never acts as the host's person: such a person signs in with satelle login.", ""},
		{"bob", "s-bob", "Outside a lease this session acts as orchestrator session " + factory.OrchestratorPrincipal("bob", "testhost", "s-bob") + ", authorised by bob", factory.OrchestratorPrincipal("bob", "testhost", "s-bob")},
	} {
		r.env.SignedIn = func(*replica.Store) (string, error) {
			if c.signedIn == "" {
				return "", errors.New("no person is mapped")
			}
			return c.signedIn, nil
		}
		text := context(t, r.run("SessionStart", c.session, map[string]any{"source": "startup"}), "SessionStart")
		if !strings.Contains(text, c.want) {
			t.Errorf("%s: context lacks %q:\n%s", c.session, c.want, text)
		}
		if c.record == "" && strings.Contains(text, "authorised by") {
			t.Errorf("%s: a session with no operator or owner signed in is named an orchestrator:\n%s", c.session, text)
		}
		b, err := os.ReadFile(filepath.Join(r.project, "runtime", "hook", "sessions", c.session+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var rec struct{ Principal string }
		if err := json.Unmarshal(b, &rec); err != nil || rec.Principal != c.record {
			t.Errorf("%s: session record principal %q, want %q (%v)", c.session, rec.Principal, c.record, err)
		}
	}
}

func TestAC3ABlankInstallNamesTheOrchestratorTheSignedInOwnerAuthorised(t *testing.T) {
	r := newRepo(t)
	r.signIn("bob")
	text := context(t, r.run("SessionStart", "s-blank", map[string]any{"source": "startup"}), "SessionStart")
	want := "Outside a lease this session acts as orchestrator session " + factory.OrchestratorPrincipal("bob", "testhost", "s-blank") + ", authorised by bob"
	for _, w := range []string{"no workflow yet", "authorised by bob, who is signed in on this machine", "it needs no orchestrator token", want} {
		if !strings.Contains(text, w) {
			t.Errorf("blank install context lacks %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "No person with role") {
		t.Errorf("blank install with the owner signed in says no such person is signed in:\n%s", text)
	}
}

func TestAC3AStoryWorktreeSessionIsNotToldNoPersonIsSignedIn(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.signIn("bob")
	r.env.Control = r.root
	r.env.Root = testutil.TempDir(t)
	gitRun(t, r.env.Root, "init", "-q", "-b", "main")
	f, err := replica.Open(r.env.runtime())
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{Env: r.env, f: f}
	state, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	pol := h.policy()
	if _, ok := h.orchestrator(pol, state); ok {
		t.Fatal("a session outside the control checkout is named an orchestrator")
	}
	line := h.principalLine(pol, state)
	if strings.Contains(line, "No person with role") || !strings.Contains(line, "not the control checkout") {
		t.Errorf("principal line outside the control checkout: %s", line)
	}
}
