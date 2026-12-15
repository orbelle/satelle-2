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
	f := r.ledger()
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := r.policyAt()
		return p.Process, r.rev, nil
	}); err != nil && !strings.Contains(err.Error(), "already") {
		r.t.Fatal(err)
	}
	st, err := f.NewStory("bob", factory.StoryFile{Title: "leased " + r.now.String()})
	if err != nil {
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
	l := worktree.Lease{Item: it.ID, Epoch: it.Lease.Epoch, Until: it.Lease.Until, Holder: "bob", Member: "self", Station: it.Station,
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
	env := r.env
	env.Root, env.Control = dir, r.root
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
	if len(ev) != 2 {
		t.Fatalf("want two hits recorded once each, got %+v", ev)
	}
	byRule := map[string]factory.Event{}
	for _, e := range ev {
		var x map[string]any
		json.Unmarshal([]byte(e.Evidence), &x)
		byRule[x["rule"].(string)] = e
		if e.Subject != w.Item || x["attributed"] != "lease" || x["mode"] != "observe" {
			t.Fatalf("attribution: %s", e.Evidence)
		}
	}
	if !strings.Contains(byRule["outside-scope"].Evidence, "notes.txt") || !strings.Contains(byRule["control"].Evidence, ".satelle/workflows/sneaky.toml") {
		t.Fatalf("hits: %+v", byRule)
	}
	// From an unbound session in the control checkout, a new control change is
	// attributed to the one live lease on this host.
	write(t, filepath.Join(r.root, ".satelle", "gates.toml"), "")
	r.run("PostToolUse", "orchestrator", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	ev = r.events(factory.OpTripwire)
	if len(ev) != 3 || ev[2].Subject != w.Item || !strings.Contains(ev[2].Evidence, `"attributed":"sole-lease"`) {
		t.Fatalf("sole lease: %+v", ev)
	}
	// With no live lease, it is a host record.
	r.now = r.now.Add((factory.LeaseSeconds + 1) * time.Second)
	write(t, filepath.Join(r.root, ".satelle", "requests.toml"), "")
	r.run("PostToolUse", "orchestrator", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "echo"}})
	if ev = r.events(factory.OpTripwire); len(ev) != 4 || ev[3].Subject != "host" {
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
}
