package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func (r *repo) declareMembers(scratch string) (member, worktrees string) {
	r.t.Helper()
	parent := filepath.Dir(r.root)
	member, worktrees = filepath.Join(parent, "member"), filepath.Join(parent, filepath.Base(r.root)+"-wt")
	body := ""
	if scratch != "" {
		body = fmt.Sprintf("scratch = %q\n", scratch)
	}
	body += fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n[members.other]\ncheckout = %q\nworktrees = %q\n",
		r.root, worktrees, member, filepath.Join(parent, "member-wt"))
	write(r.t, filepath.Join(r.root, ".satelle", "members.local.toml"), body)
	return member, worktrees
}

func TestAC1LoadBoundaryNamesEveryWritableRoot(t *testing.T) {
	r := newRepo(t)
	scratch := filepath.Join(filepath.Dir(r.root), "scratch")
	member, worktrees := r.declareMembers(scratch)
	b, err := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	root := physicalPath(r.root)
	want := []string{root, filepath.Join(root, ".satelle", "runtime"), resolveExisting(member), resolveExisting(filepath.Join(filepath.Dir(r.root), "member-wt")),
		resolveExisting(worktrees), resolveExisting(scratch)}
	slices.Sort(want)
	if got := b.Roots(); !slices.Equal(got, want) {
		t.Fatalf("roots:\n got %v\nwant %v", got, want)
	}
	if len(b.Members) != 2 || b.Members[0].Name != "other" || b.Members[1].Name != "self" {
		t.Fatalf("members: %+v", b.Members)
	}
	for p, in := range map[string]bool{
		filepath.Join(r.root, "src", "a.go"):           true,
		filepath.Join(member, "deep", "x"):             true,
		filepath.Join(scratch, "tmp"):                  true,
		filepath.Join(filepath.Dir(r.root), "clone"):   false,
		filepath.Join(r.root, "..", "elsewhere"):       false,
		filepath.Join(filepath.Dir(r.root), "member2"): false,
	} {
		if b.Contains(p) != in {
			t.Errorf("Contains(%s) = %t, want %t", p, !in, in)
		}
	}
}

func TestAC2OutsideFactoryRefusedInEveryMode(t *testing.T) {
	outsideOf := func(r *repo) string {
		return filepath.Join(filepath.Dir(filepath.Dir(r.root)), "other-factory", "x.go")
	}
	check := func(t *testing.T, r *repo, out []byte, target string) {
		t.Helper()
		reason := deny(t, out)
		if !strings.Contains(reason, "rule "+RuleOutsideFactory) || !strings.Contains(reason, target) || !strings.Contains(reason, physicalPath(r.root)) {
			t.Fatalf("refusal text: %s", reason)
		}
	}
	t.Run("blank install", func(t *testing.T) {
		r := newRepo(t)
		target := outsideOf(r)
		check(t, r, r.run("PreToolUse", "s1", r.writeTool(target)), target)
		ev := r.events(factory.OpRefused)
		if len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"rule":"outside-factory"`) || !strings.Contains(ev[0].Evidence, `"boundary":[`) {
			t.Fatalf("refused: %+v", ev)
		}
	})
	t.Run("observe unbound", func(t *testing.T) {
		r := newRepo(t)
		r.apply()
		target := outsideOf(r)
		check(t, r, r.run("PreToolUse", "s1", r.writeTool(target)), target)
		check(t, r, r.run("PreToolUse", "s1", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": filepath.Join(r.root, "..", "..", "y")}}), "")
		if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
			t.Fatalf("an outside-factory write is refused, not would_refuse: %d", n)
		}
		if ev := r.events(factory.OpRefused); len(ev) != 2 || !strings.Contains(ev[0].Evidence, `"mode":"every"`) {
			t.Fatalf("refused: %+v", ev)
		}
	})
	t.Run("observe bound in worktree", func(t *testing.T) {
		r := newRepo(t)
		r.apply()
		w := r.lease()
		r.runIn(w.Worktree, "SessionStart", "s1", nil)
		target := outsideOf(r)
		check(t, r, r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(target)), target)
		if out := r.runIn(w.Worktree, "PreToolUse", "s1", r.writeTool(filepath.Join(w.Worktree, "src", "a.go"))); len(out) != 0 {
			t.Fatalf("an in-scope write inside the boundary is not refused: %s", out)
		}
		ev := r.events(factory.OpRefused)
		if len(ev) != 1 || ev[0].Subject != w.Item {
			t.Fatalf("refused on the bound item: %+v", ev)
		}
	})
	t.Run("observe in a member checkout", func(t *testing.T) {
		r := newRepo(t)
		r.apply()
		member, _ := r.declareMembers("")
		if err := os.MkdirAll(member, 0o755); err != nil {
			t.Fatal(err)
		}
		env := r.env
		env.Root, env.Control, env.Member = member, r.root, "other"
		runMember := func(extra map[string]any) []byte {
			m := map[string]any{"session_id": "s1", "cwd": member, "hook_event_name": "PreToolUse", "tool_use_id": "t1"}
			for k, v := range extra {
				m[k] = v
			}
			in, _ := json.Marshal(m)
			out, err := Handle(env, "PreToolUse", in)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		target := outsideOf(r)
		check(t, r, runMember(r.writeTool(target)), target)
		if out := runMember(r.writeTool(filepath.Join(member, "a.go"))); len(out) != 0 {
			t.Fatalf("a write inside the member checkout is not refused: %s", out)
		}
		if ev := r.events(factory.OpRefused); len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"rule":"outside-factory"`) {
			t.Fatalf("refused: %+v", ev)
		}
		if n := len(r.events(factory.OpWouldRefuse)); n != 0 {
			t.Fatalf("a member checkout judges no scope rule inside the boundary: %d would_refuse", n)
		}
		runMember(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "true"}})
		if entries, _ := os.ReadDir(filepath.Join(r.project, "runtime", "hook", "listings")); len(entries) != 1 {
			t.Fatalf("a shell call in a member checkout records the listing the tripwire compares: %d", len(entries))
		}
	})
	t.Run("enforce", func(t *testing.T) {
		r := newRepo(t)
		r.apply()
		r.setModes("enforce", "")
		target := outsideOf(r)
		check(t, r, r.run("PreToolUse", "s1", r.writeTool(target)), target)
	})
	t.Run("scratch is inside", func(t *testing.T) {
		r := newRepo(t)
		r.apply()
		scratch := filepath.Join(filepath.Dir(filepath.Dir(r.root)), "scratch-"+filepath.Base(r.root))
		r.declareMembers(scratch)
		if out := r.run("PreToolUse", "s1", r.writeTool(filepath.Join(scratch, "t.txt"))); len(out) != 0 {
			t.Fatalf("the declared scratch directory is inside the boundary: %s", out)
		}
	})
}

func TestAC4SessionContextSaysWhetherShellContainmentIsEnforced(t *testing.T) {
	defer func(old func(string) (string, error)) { lookPath = old }(lookPath)
	r := newRepo(t)
	r.apply()
	lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	text := context(t, r.run("SessionStart", "s1", nil), "SessionStart")
	if !strings.Contains(text, "Shell containment is not enforced for claude") || !strings.Contains(text, "bwrap, socat") ||
		!strings.Contains(text, "install bubblewrap and socat") || !strings.Contains(text, "Factory boundary: ") {
		t.Fatalf("context:\n%s", text)
	}
	lookPath = func(p string) (string, error) { return "/usr/bin/" + p, nil }
	text = context(t, r.run("SessionStart", "s2", nil), "SessionStart")
	if !strings.Contains(text, "not enforced for claude on this host (missing: sandbox settings)") || !strings.Contains(text, "satelle install --harness claude") {
		t.Fatalf("binaries alone are not containment; the sandbox settings must be installed:\n%s", text)
	}
	o := opts(r)
	o.Policy = r.policyAt()
	if _, err := Install(o); err != nil {
		t.Fatal(err)
	}
	text = context(t, r.run("SessionStart", "s3", nil), "SessionStart")
	if !strings.Contains(text, "shell writes are confined to the factory boundary") {
		t.Fatalf("context:\n%s", text)
	}
	local := filepath.Join(r.root, ".claude", "settings.local.json")
	write(t, local, `{"sandbox": {"enabled": false}}`)
	if c := Containment("claude", ClaudeSettings(r.root)...); c.Enforced || !slices.Contains(c.Missing, "sandbox settings") {
		t.Fatalf("a local override turning the sandbox off is not containment: %+v", c)
	}
	launched := filepath.Join(t.TempDir(), "claude-settings.json")
	write(t, launched, `{"sandbox": {"enabled": true, "allowUnsandboxedCommands": false}}`)
	t.Setenv(SettingsEnv, launched)
	if c := Containment("claude", ClaudeSettings(r.root)...); !c.Enforced {
		t.Fatalf("the launch settings Satelle passes with --settings take precedence: %+v", c)
	}
	os.Remove(local)
	if c := Containment("grok", ClaudeSettings(r.root)...); c.Enforced || !strings.Contains(c.Line(), "not enforced for grok") || !strings.Contains(c.Line(), "OS sandbox") {
		t.Fatalf("grok: %+v", c)
	}
	p := r.policyAt()
	p.Agents = map[string]kernel.Agent{"g": {Harness: "grok"}, "c": {Harness: "claude"}}
	if got := Harnesses(p); !slices.Equal(got, []string{"claude", "grok"}) {
		t.Fatalf("harnesses: %v", got)
	}
}

func TestAC4TripwireHoldsTheItemOnAWriteOutsideTheBoundary(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": "true"}}
	if out := r.runIn(w.Worktree, "PreToolUse", "s1", bash); len(out) != 0 {
		t.Fatalf("Bash gets no decision: %s", out)
	}
	if err := os.Mkdir(filepath.Join(w.Worktree, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", bash)
	if it := r.state().Items[w.Item]; it.Hold != nil {
		t.Fatalf("a write inside the boundary holds nothing: %+v", it.Hold)
	}
	bash["tool_use_id"] = "t2"
	r.runIn(w.Worktree, "PreToolUse", "s1", bash)
	another := filepath.Join(filepath.Dir(r.root), "another-factory-sto_1")
	write(t, filepath.Join(another, ".git"), "gitdir: /elsewhere/.git/worktrees/sto_1\n")
	clone := filepath.Join(filepath.Dir(r.root), "cloned-factory")
	if err := os.Mkdir(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", bash)
	it := r.state().Items[w.Item]
	if it.Hold == nil || it.Hold.Obligation != factory.Containment || it.Lease != nil || !strings.Contains(it.Hold.Evidence, "cloned-factory") {
		t.Fatalf("hold: %+v lease %+v", it.Hold, it.Lease)
	}
	trip := r.events(factory.OpTripwire)
	if len(trip) != 1 || !strings.Contains(trip[0].Evidence, `"rule":"outside-factory"`) {
		t.Fatalf("tripwire: %+v", trip)
	}
	var ev struct{ Paths []string }
	if err := json.Unmarshal([]byte(trip[0].Evidence), &ev); err != nil || len(ev.Paths) != 1 || ev.Paths[0] != resolveExisting(clone) {
		t.Fatalf("paths: %+v %v", ev, err)
	}
	if err := r.ledger().Unpark("bob", w.Item, "the clone was removed"); err != nil {
		t.Fatalf("a person releases a containment hold with unpark: %v", err)
	}
	if it := r.state().Items[w.Item]; it.Hold != nil {
		t.Fatalf("still held: %+v", it.Hold)
	}
}

func TestAC4TripwireIgnoresReadOnlyToolsAndTheScratchDirectorysParent(t *testing.T) {
	r := newRepo(t)
	r.apply()
	shared := filepath.Join(filepath.Dir(r.root), "shared-tmp")
	r.declareMembers(filepath.Join(shared, "scratch"))
	if err := os.MkdirAll(filepath.Join(shared, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range b.Watched() {
		if dir == resolveExisting(shared) || slices.Contains(tempDirs(), dir) {
			t.Fatalf("the scratch directory's parent or a temp directory is watched: %v", b.Watched())
		}
	}
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	read := map[string]any{"tool_name": "Read", "tool_use_id": "t1", "tool_input": map[string]any{"file_path": filepath.Join(r.root, "README.md")}}
	r.runIn(w.Worktree, "PreToolUse", "s1", read)
	if err := os.Mkdir(filepath.Join(filepath.Dir(r.root), "made-by-another-process"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", read)
	bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t2", "tool_input": map[string]any{"command": "true"}}
	r.runIn(w.Worktree, "PreToolUse", "s1", bash)
	if err := os.Mkdir(filepath.Join(shared, "satelle-hook.123"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", bash)
	if it := r.state().Items[w.Item]; it.Hold != nil || len(r.events(factory.OpTripwire)) != 0 {
		t.Fatalf("a read-only tool or an entry beside the scratch directory held the item: %+v", it.Hold)
	}
}

func TestAC4TripwireWatchesTheCheckoutsParentWhenScratchSitsBesideThem(t *testing.T) {
	r := newRepo(t)
	r.apply()
	scratch := filepath.Join(filepath.Dir(r.root), "scratch")
	r.declareMembers(scratch)
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if parent := resolveExisting(filepath.Dir(r.root)); !slices.Contains(b.Watched(), parent) {
		t.Fatalf("the checkouts' parent %s is not watched: %v", parent, b.Watched())
	}
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": "true"}}
	r.runIn(w.Worktree, "PreToolUse", "s1", bash)
	if err := os.Mkdir(filepath.Join(scratch, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(filepath.Dir(r.root), "cloned-factory")
	if err := os.Mkdir(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", bash)
	if it := r.state().Items[w.Item]; it.Hold == nil || !strings.Contains(it.Hold.Evidence, "cloned-factory") || strings.Contains(it.Hold.Evidence, "inside") {
		t.Fatalf("a clone beside the checkouts, with scratch beside them too, is not held: %+v", it.Hold)
	}
}

func TestAC4TripwireDoesNotHoldForAnUnboundSession(t *testing.T) {
	r := newRepo(t)
	r.apply()
	bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": "true"}}
	r.run("PreToolUse", "s1", bash)
	if err := os.Mkdir(filepath.Join(filepath.Dir(r.root), "clone"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.run("PostToolUse", "s1", bash)
	if trip := r.events(factory.OpTripwire); len(trip) != 1 || trip[0].Subject != "host" {
		t.Fatalf("an unbound session's hit is recorded against the host: %+v", trip)
	}
}
