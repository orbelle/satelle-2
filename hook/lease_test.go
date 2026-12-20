package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

func (r *repo) ledger() *factory.Factory {
	r.t.Helper()
	f, err := factory.Open(filepath.Join(r.project, "runtime"))
	if err != nil {
		r.t.Fatal(err)
	}
	f.Clock = func() time.Time { return r.now }
	return f
}

func (r *repo) state() *factory.State {
	r.t.Helper()
	s, err := r.ledger().Snapshot()
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

// lease raises a story, applies the policy (r.apply first), opens it for
// bob as satelle open does (claim, worktree, lease file and pointer) and
// returns the lease file.
func (r *repo) lease() worktree.Lease {
	r.t.Helper()
	return r.leaseOf("self")
}

func (r *repo) leaseOf(member string) worktree.Lease {
	r.t.Helper()
	f := r.ledger()
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := r.policyAt()
		return p.Process, r.rev, nil
	}); err != nil && !strings.Contains(err.Error(), "already") {
		r.t.Fatal(err)
	}
	st, err := f.NewStory("bob", factory.StoryFile{Title: "leased " + member + " " + r.now.String(), Member: member})
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", st.ID); err != nil {
		r.t.Fatal(err)
	}
	it, err := f.Claim("bob", factory.Claim{Item: st.ID, Interactive: true})
	if err != nil {
		r.t.Fatal(err)
	}
	w, err := gitx.EnsureWorktree(r.root, filepath.Join(filepath.Dir(r.root), filepath.Base(r.root)+"-wt"), it.ID, "main", "")
	if err != nil {
		r.t.Fatal(err)
	}
	if err := f.RecordWorktree("bob", it.ID, it.Lease.Epoch, w.Branch, w.Base); err != nil {
		r.t.Fatal(err)
	}
	l := worktree.Lease{Item: it.ID, Epoch: it.Lease.Epoch, Until: it.Lease.Until, Holder: "bob", Member: member, Station: it.Station,
		Base: w.Base, Policy: r.rev, Branch: w.Branch, Worktree: w.Path, Checkout: r.root, Project: r.project}
	if err := worktree.Write(filepath.Join(r.project, "runtime"), l); err != nil {
		r.t.Fatal(err)
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: r.project, Item: it.ID}); err != nil {
		r.t.Fatal(err)
	}
	return l
}

func (r *repo) policyAt() *policy.Policy {
	r.t.Helper()
	h := &handler{Env: r.env}
	p := h.policy()
	if p.p == nil {
		r.t.Fatalf("no applied policy: %v", p.err)
	}
	return p.p
}

// runIn runs a hook event for a session working in dir (a story worktree).
func (r *repo) runIn(dir, event, session string, extra map[string]any) []byte {
	r.t.Helper()
	return r.runLaunched(dir, Launch{}, event, session, extra)
}

// runLaunched is runIn for a session satelle open launched with identity l.
func (r *repo) runLaunched(dir string, l Launch, event, session string, extra map[string]any) []byte {
	r.t.Helper()
	env := r.env
	env.Root, env.Control, env.Launch = dir, r.root, l
	m := map[string]any{"session_id": session, "cwd": dir, "hook_event_name": event}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	out, err := Handle(env, event, b)
	if err != nil {
		r.t.Fatalf("%s: %v", event, err)
	}
	return out
}

func TestTripwireRecordsOutOfScopeAndControlChangesOnce(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	write(t, filepath.Join(w.Worktree, "src", "ok.go"), "package x\n")
	write(t, filepath.Join(w.Worktree, "notes.txt"), "shell wrote this\n")
	write(t, filepath.Join(r.root, ".satelle", "workflows", "sneaky.toml"), "name = \"x\"\n")
	write(t, filepath.Join(r.root, ".satelle", "members.local.toml"), "")
	for range 2 {
		r.runIn(w.Worktree, "PostToolUse", "s1", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	}
	ev := r.events(factory.OpTripwire)
	if len(ev) != 1 {
		t.Fatalf("want both hits in one observation recorded once, got %+v", ev)
	}
	var x struct {
		Attributed, Mode string
		Count            int
		Paths            []struct{ Path, Rule string }
	}
	json.Unmarshal([]byte(ev[0].Evidence), &x)
	if ev[0].Subject != w.Item || x.Attributed != "lease" || x.Mode != "observe" {
		t.Fatalf("attribution: %s", ev[0].Evidence)
	}
	byRule := map[string]string{}
	for _, p := range x.Paths {
		byRule[p.Rule] = p.Path
	}
	if x.Count != 2 || byRule["outside-scope"] != "notes.txt" || byRule["control"] != ".satelle/workflows/sneaky.toml" {
		t.Fatalf("hits: %s", ev[0].Evidence)
	}
	write(t, filepath.Join(r.root, ".satelle", "gates.toml"), "")
	r.run("PostToolUse", "orchestrator", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	ev = r.events(factory.OpTripwire)
	if len(ev) != 2 || ev[1].Subject != w.Item || !strings.Contains(ev[1].Evidence, `"attributed":"sole-lease"`) || !strings.Contains(ev[1].Evidence, ".satelle/gates.toml") {
		t.Fatalf("sole lease: %+v", ev)
	}
	r.now = r.now.Add((factory.LeaseSeconds + 1) * time.Second)
	write(t, filepath.Join(r.root, ".satelle", "requests.toml"), "")
	r.run("PostToolUse", "orchestrator", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	if ev = r.events(factory.OpTripwire); len(ev) != 3 || ev[2].Subject != "host" || !strings.Contains(ev[2].Evidence, `"count":1`) {
		t.Fatalf("host: %+v", ev)
	}
}

func TestInteractiveLeaseRenewedByItsHookAfterAThird(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	until := r.state().Items[w.Item].Lease.Until
	r.runIn(w.Worktree, "PostToolUse", "s1", map[string]any{"tool_name": "Bash"})
	if got := r.state().Items[w.Item].Lease.Until; got != until {
		t.Fatal("renewed before a third had passed")
	}
	r.now = r.now.Add(110 * time.Second)
	r.runIn(w.Worktree, "PostToolUse", "s2", map[string]any{"tool_name": "Bash"})
	if got := r.state().Items[w.Item].Lease.Until; got != until {
		t.Fatal("an unbound session renewed")
	}
	r.runIn(w.Worktree, "PostToolUse", "s1", map[string]any{"tool_name": "Bash"})
	if got := r.state().Items[w.Item].Lease.Until; got != r.now.UnixMilli()+factory.LeaseSeconds*1000 {
		t.Fatalf("not renewed: %d", got)
	}
	// The lease file follows the renewal (rework item 5).
	if l, err := worktree.Read(filepath.Join(r.project, "runtime"), w.Item); err != nil || l.Until != r.now.UnixMilli()+factory.LeaseSeconds*1000 || l.Session != "s1" {
		t.Fatalf("lease file after renewal: %+v %v", l, err)
	}
}

// Rework item 1: a hook whose launch identity (SATELLE_ITEM, SATELLE_EPOCH)
// is not the lease of the worktree it runs in neither binds nor renews it;
// the hook still succeeds and the write is recorded as no-lease.
func TestMismatchedLaunchNeitherBindsNorRenews(t *testing.T) {
	r := newRepo(t)
	r.apply()
	w := r.lease()
	write := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": filepath.Join(w.Worktree, "src", "a.go"), "content": "x"}}
	for _, l := range []Launch{{w.Item, w.Epoch + 1}, {"sto_00000000", w.Epoch}} {
		out := r.runLaunched(w.Worktree, l, "SessionStart", "old", nil)
		if !strings.Contains(string(out), "launched for "+l.Item) {
			t.Fatalf("context must explain the mismatch: %s", out)
		}
		r.runLaunched(w.Worktree, l, "PreToolUse", "old", write)
		if s := r.state().Items[w.Item].Lease.Session; s != "" {
			t.Fatalf("a mismatched launch bound the lease to %q", s)
		}
	}
	refusals := r.events(factory.OpWouldRefuse)
	if len(refusals) != 2 || !strings.Contains(refusals[0].Evidence, `"rule":"no-lease"`) || !strings.Contains(refusals[0].Evidence, "launched for") {
		t.Fatalf("would_refuse: %+v", refusals)
	}
	// The session launched for this lease binds; a renewal from a hook whose
	// identity is stale does not happen.
	r.runLaunched(w.Worktree, Launch{w.Item, w.Epoch}, "SessionStart", "s1", nil)
	if s := r.state().Items[w.Item].Lease.Session; s != "s1" {
		t.Fatalf("the launched session did not bind: %q", s)
	}
	until := r.state().Items[w.Item].Lease.Until
	r.now = r.now.Add(110 * time.Second)
	r.runLaunched(w.Worktree, Launch{w.Item, w.Epoch + 1}, "PostToolUse", "s1", map[string]any{"tool_name": "Bash"})
	if got := r.state().Items[w.Item].Lease.Until; got != until {
		t.Fatal("a mismatched hook renewed the lease")
	}
}
