package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// setModes commits satelle.toml with the given top-level and [hooks.claude]
// modes ("" leaves one out) and makes that commit the revision the hook
// reads. The ledger's applied policy is untouched: the hook reads the policy
// at the applied revision through git (SPEC 9.2).
func (r *repo) setModes(top, claude string) {
	r.t.Helper()
	body := "name = \"demo\"\n"
	if top != "" {
		body += "mode = \"" + top + "\"\n"
	}
	body += "[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n"
	if claude != "" {
		body += "[hooks.claude]\nmode = \"" + claude + "\"\n"
	}
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), body)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "--allow-empty", "-m", "modes "+top+"/"+claude)
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

type decision struct {
	HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
}

func deny(t *testing.T, out []byte) string {
	t.Helper()
	var v decision
	if err := json.Unmarshal(out, &v); err != nil || v.HookSpecificOutput.PermissionDecision != "deny" || v.HookSpecificOutput.HookEventName != "PreToolUse" {
		t.Fatalf("want a deny decision, got %q (%v)", out, err)
	}
	return v.HookSpecificOutput.PermissionDecisionReason
}

func (r *repo) writeTool(path string) map[string]any {
	return map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": path}}
}

// AC1: under [hooks.claude] mode = "enforce", or the top-level mode with no
// [hooks.claude] (the most specific wins), a refused file-tool write prints
// a deny whose text names the rule, the path, why and what to do instead, and
// records refused (not would_refuse) with the same fields.
func TestEnforceDeniesWithGuidanceAndRecordsRefused(t *testing.T) {
	for _, modes := range [][2]string{{"observe", "enforce"}, {"enforce", ""}} {
		r := newRepo(t)
		r.apply()
		r.setModes(modes[0], modes[1])
		text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
		if !strings.Contains(text, "enforce mode for claude hooks") || !strings.Contains(text, "mode enforce") {
			t.Fatalf("%v: context must say enforce:\n%s", modes, text)
		}
		reason := deny(t, r.run("PreToolUse", "s1", r.writeTool(filepath.Join(r.root, "src", "a.go"))))
		for _, want := range []string{"rule no-lease", "src/a.go", "Why: No live lease covers this checkout", "Instead: open a story lease with satelle open ITEM"} {
			if !strings.Contains(reason, want) {
				t.Errorf("%v: refusal text lacks %q: %s", modes, want, reason)
			}
		}
		reason = deny(t, r.run("PreToolUse", "s1", r.writeTool(filepath.Join(r.root, ".satelle", "satelle.toml"))))
		if !strings.Contains(reason, "rule protected-path") || !strings.Contains(reason, ".satelle/satelle.toml") || !strings.Contains(reason, "process story") {
			t.Errorf("%v: protected-path text: %s", modes, reason)
		}
		if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
			t.Fatalf("%v: enforce records refused, not would_refuse: %d", modes, n)
		}
		ev := r.events(factory.OpRefused)
		if len(ev) != 2 {
			t.Fatalf("%v: want 2 refused events, got %+v", modes, ev)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(ev[0].Evidence), &got); err != nil {
			t.Fatal(err)
		}
		for k, want := range map[string]any{"rule": "no-lease", "path": "src/a.go", "harness": "claude", "tool": "Write", "mode": "enforce", "policy": r.rev} {
			if got[k] != want {
				t.Errorf("%v: refused %s = %v, want %v", modes, k, got[k], want)
			}
		}
		for _, k := range []string{"reason", "instead", "checks", "sees"} {
			if got[k] == nil || got[k] == "" {
				t.Errorf("%v: refused lacks %s: %s", modes, k, ev[0].Evidence)
			}
		}
		// Calls nothing refuses still print no decision: never an allow.
		if out := r.run("PreToolUse", "s1", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}); len(out) != 0 {
			t.Fatalf("%v: Bash printed %s", modes, out)
		}
	}
}

// AC2: the same writes in observe (including [hooks.claude] observe under a
// top-level enforce) record would_refuse and print nothing, exactly as before.
func TestObserveRecordsWouldRefuseAndPrintsNothing(t *testing.T) {
	for _, modes := range [][2]string{{"observe", ""}, {"enforce", "observe"}, {"", ""}} {
		r := newRepo(t)
		r.apply()
		r.setModes(modes[0], modes[1])
		for _, p := range []string{filepath.Join(r.root, "src", "a.go"), filepath.Join(r.root, ".satelle", "satelle.toml")} {
			if out := r.run("PreToolUse", "s1", r.writeTool(p)); len(out) != 0 {
				t.Fatalf("%v: observe printed %s", modes, out)
			}
		}
		if ev := r.events(factory.OpWouldRefuse); len(ev) != 2 || !strings.Contains(ev[0].Evidence, `"mode":"observe"`) {
			t.Fatalf("%v: would_refuse: %+v", modes, ev)
		}
		if n := len(r.events(factory.OpRefused)); n != 0 {
			t.Fatalf("%v: observe refused %d", modes, n)
		}
	}
}

// AC4: in enforce, a hook that fails (unreadable ledger, unreadable policy,
// garbage input) returns an error and no output, which the binary turns into
// an allow and a gap line; it never denies by failing (SPEC 9.3).
func TestEnforceFailureIsAnErrorNeverADeny(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("", "enforce")
	in := r.in("PreToolUse", "s1", r.writeTool(filepath.Join(r.root, "src", "a.go")))
	if out, err := Handle(r.env, "PreToolUse", []byte("}{")); err == nil || len(out) != 0 {
		t.Fatalf("garbage: %q %v", out, err)
	}
	good := r.rev
	r.rev = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	if out, err := Handle(r.env, "PreToolUse", in); err == nil || len(out) != 0 {
		t.Fatalf("unreadable policy: %q %v", out, err)
	}
	r.rev = good
	state := filepath.Join(r.project, "runtime", "state.json")
	if err := os.WriteFile(state, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := Handle(r.env, "PreToolUse", in); err == nil || len(out) != 0 {
		t.Fatalf("unreadable ledger: %q %v", out, err)
	}
}

// AC5: in enforce, the session bound to the worktree's lease writes inside
// its story's scope with nothing refused; its write into .satelle/ is refused
// (a delivery story is not a process story), and so is a second session's.
func TestEnforceBoundSessionInScopeIsNotRefused(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	r.setModes("", "enforce")
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	if out := r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(filepath.Join(w.Worktree, "src", "a.go"))); len(out) != 0 {
		t.Fatalf("in-scope write of the bound session: %s", out)
	}
	if n := len(r.events(factory.OpRefused)); n != 0 {
		t.Fatalf("in-scope write refused: %d", n)
	}
	reason := deny(t, r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(filepath.Join(w.Worktree, ".satelle", "workflows", "delivery.toml"))))
	if !strings.Contains(reason, "protected-path") {
		t.Fatalf("process file from a delivery story: %s", reason)
	}
	reason = deny(t, r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(filepath.Join(w.Worktree, "main.go"))))
	if !strings.Contains(reason, "outside-scope") || !strings.Contains(reason, "Instead: write only inside the station's scope") {
		t.Fatalf("outside scope: %s", reason)
	}
	reason = deny(t, r.runIn(w.Worktree, "PreToolUse", "s2", r.writeTool(filepath.Join(w.Worktree, "src", "a.go"))))
	if !strings.Contains(reason, "unbound-session") || !strings.Contains(reason, "satelle open ITEM") {
		t.Fatalf("second session: %s", reason)
	}
	if ev := r.events(factory.OpRefused); len(ev) != 3 || ev[0].Subject != w.Item {
		t.Fatalf("refused: %+v", ev)
	}
}

// AC5: only a process story (bound to a workflow with an apply station whose
// station scope declares the path) writes .satelle/ process files; its
// runtime and .git are refused to everyone.
func TestProcessStoryWritesProcessFiles(t *testing.T) {
	r := newRepo(t)
	r.apply()
	p := r.policyAt()
	sub := p.Workflows["delivery"]
	code := sub.Stations["code"]
	code.Scope.Write = []string{".satelle/**"}
	code.Scope.Deny = []string{".satelle/runtime/**"}
	land := sub.Stations["done"]
	land.Terminal, land.Action = false, "apply"
	sub.Stations = map[string]kernel.Station{"code": code, "apply": land}
	p.Workflows = map[string]kernel.Flow{"delivery": p.Workflows["delivery"], "substrate": sub}
	process := &factory.Item{ID: "sto_00000001", Kind: "story", Workflow: "substrate", Station: "code"}
	delivery := &factory.Item{ID: "sto_00000002", Kind: "story", Workflow: "delivery", Station: "code"}
	for _, tc := range []struct {
		name string
		it   *factory.Item
		path string
		rule string
	}{
		{"process story, process file", process, ".satelle/workflows/delivery.toml", ""},
		{"process story, runtime", process, ".satelle/runtime/state.json", "protected-path"},
		{"process story, git", process, ".git/config", "protected-path"},
		{"delivery story, process file", delivery, ".satelle/workflows/delivery.toml", "protected-path"},
		{"no lease, process file", nil, ".satelle/satelle.toml", "protected-path"},
	} {
		got := Decide(r.root, r.root, filepath.Join(r.root, tc.path), Bound{Item: tc.it}, p)
		switch {
		case tc.rule == "" && got != nil, tc.rule != "" && (got == nil || got.Rule != tc.rule):
			t.Errorf("%s: got %+v, want %q", tc.name, got, tc.rule)
		}
		if got != nil && got.Instead == "" {
			t.Errorf("%s: a refusal says what to do instead: %+v", tc.name, got)
		}
	}
}

// AC6: a person's live escape (--all, or naming the item) makes enforce
// behave as observe for its window: would_refuse marked escaped, no decision
// printed. One recorded by a non-person, or past its window, changes nothing.
func TestEscapeTurnsEnforceIntoObserveForItsWindow(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("", "enforce")
	f := r.ledger()
	if err := f.AddPrincipal("bob", "bot", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordEscape("bot", factory.Escape{Scope: "all", Reason: "r", Until: r.now.Add(time.Hour).Format(time.RFC3339)}); err == nil {
		t.Fatal("an agent cannot escape")
	}
	if err := f.RecordEscape("bob", factory.Escape{Scope: "all", Reason: "hook misfires", Until: r.now.Add(time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if out := r.run("PreToolUse", "s1", r.writeTool(filepath.Join(r.root, "src", "a.go"))); len(out) != 0 {
		t.Fatalf("escaped: printed %s", out)
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"escaped":true`) || !strings.Contains(ev[0].Evidence, `"mode":"observe"`) {
		t.Fatalf("escaped would_refuse: %+v", ev)
	}
	r.now = r.now.Add(time.Hour + time.Second)
	deny(t, r.run("PreToolUse", "s1", r.writeTool(filepath.Join(r.root, "src", "a.go"))))
	if n := len(r.events(factory.OpRefused)); n != 1 {
		t.Fatalf("after the window enforce resumes: %d refused", n)
	}
}
