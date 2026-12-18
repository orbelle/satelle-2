package intake

import (
	"context"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

const rev = "1111111111111111111111111111111111111111"

func flowWith(st kernel.Station) kernel.Flow {
	return kernel.Flow{Name: "sample", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": st, "done": {Terminal: true}}}
}

// ledger applies a policy with one workflow whose start station is st and
// gates gates, and raises one story titled title.
func ledger(t *testing.T, st kernel.Station, gates map[string]kernel.Gate, title string) (*factory.Factory, string) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob", Origin: factory.Origin{Host: "nuc", Session: "s-init"}})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"sample": flowWith(st)}}
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"make": "true"}}, "satelle-2": {}}
	flow := p.Workflows["sample"]
	flow.Mode = kernel.Enforce
	p.Workflows["sample"] = flow
	p.Gates = gates
	load := func(kernel.Authority, string) (kernel.Process, string, error) { return p, rev, nil }
	if _, err := f.ApplyPolicy("bob", "", load); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	return f, r.ID
}

func fieldsGate(field string) map[string]kernel.Gate {
	return map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: field, Op: "present"}}}}
}

func TestRun(t *testing.T) {
	start := kernel.Station{Gates: []string{"probe"}, Next: "done"}
	cases := []struct {
		name    string
		station kernel.Station
		gates   map[string]kernel.Gate
		title   string
		cancel  bool
		wantErr string
		done    bool // the item finished: every check passed
		changed bool // the ledger recorded a check
		inbox   bool
	}{
		{name: "accepts a story that satisfies the fields", station: start, gates: fieldsGate("title"), title: "one", done: true, changed: true},
		{name: "AC1 leaves a story failing a required field unplaced in the inbox", station: start, gates: fieldsGate("intent"), title: "one", inbox: true},
		{name: "leaves a station with a command alone", station: kernel.Station{Gates: []string{"probe"}, Command: "make", Next: "done"}, gates: fieldsGate("title"), title: "one", wantErr: "not a checks-only station"},
		{name: "leaves a station with no next", station: kernel.Station{Gates: []string{"probe"}}, gates: fieldsGate("title"), title: "one", wantErr: "not a checks-only station"},
		{name: "leaves a worktree station alone", station: kernel.Station{Gates: []string{"probe"}, Worktree: true, Next: "done"}, gates: fieldsGate("title"), title: "one"},
		{name: "leaves a station gated by a non-fields builtin alone", station: start, gates: map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "scope"}}, title: "one"},
		{name: "refuses a gate that is not a check", station: start, gates: map[string]kernel.Gate{"probe": {Kind: "review", Builtin: "fields"}}, title: "one", wantErr: "is not a check"},
		{name: "refuses an invalid timeout", station: start, gates: map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Timeout: "soon"}}, title: "one", wantErr: "invalid timeout"},
		{name: "refuses a shape gate for a kind without a shape", station: start, gates: map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Shape: true}}, title: "one", wantErr: "declares no shape"},
		{name: "stops on a cancelled context", station: start, gates: fieldsGate("title"), title: "one", cancel: true, wantErr: "context canceled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, id := ledger(t, c.station, c.gates, c.title)
			before, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.cancel {
				cancel()
			}
			err = Run(ctx, f, id)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("error %v, want %q", err, c.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			after, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			it := after.Items[id]
			if it.Done != c.done {
				t.Fatalf("done = %v, want %v", it.Done, c.done)
			}
			if got := len(after.Events) != len(before.Events); got != c.changed {
				t.Fatalf("ledger changed = %v, want %v", got, c.changed)
			}
			if c.inbox != it.InInbox() {
				t.Fatalf("in the inbox = %v, want %v: %+v", it.InInbox(), c.inbox, it)
			}
			if c.changed && !c.done && it.Station != "backlog" {
				t.Fatalf("rejected story left its start station: %q", it.Station)
			}
		})
	}
}

func TestRunLeavesUnknownAndFinishedItemsAlone(t *testing.T) {
	f, id := ledger(t, kernel.Station{Gates: []string{"probe"}, Next: "done"}, fieldsGate("title"), "one")
	if err := Run(context.Background(), f, "sto-missing"); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), f, id); err != nil {
		t.Fatal(err)
	}
	before, _ := f.Snapshot()
	if err := Run(context.Background(), f, id); err != nil {
		t.Fatal(err)
	}
	after, _ := f.Snapshot()
	if len(after.Events) != len(before.Events) {
		t.Fatal("a finished item was presented again")
	}
}

func TestFieldsOnly(t *testing.T) {
	gated := kernel.Station{Gates: []string{"g"}, Next: "done"}
	with := func(f func(*kernel.Station)) kernel.Station { s := gated; f(&s); return s }
	cases := []struct {
		name string
		st   kernel.Station
		at   string
		want bool
	}{
		{"gated start station", gated, "backlog", true},
		{"not the start station", gated, "done", false},
		{"no gates", kernel.Station{Next: "done"}, "backlog", false},
		{"performed by an agent", with(func(s *kernel.Station) { s.Agent = "a" }), "backlog", false},
		{"performed by a task", with(func(s *kernel.Station) { s.Task = "t" }), "backlog", false},
		{"worktree", with(func(s *kernel.Station) { s.Worktree = true }), "backlog", false},
		{"action", with(func(s *kernel.Station) { s.Action = "apply" }), "backlog", false},
		{"wait", with(func(s *kernel.Station) { s.Wait = "approval" }), "backlog", false},
		{"outputs", with(func(s *kernel.Station) { s.Outputs = []string{"x"} }), "backlog", false},
	}
	for _, c := range cases {
		flow := flowWith(c.st)
		if c.at == "done" {
			flow.Stations["done"] = c.st
		}
		if got := FieldsOnly(flow, c.at); got != c.want {
			t.Errorf("%s: FieldsOnly = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFields(t *testing.T) {
	item := &factory.Item{Fields: map[string]string{"title": "one"}}
	gate := func(checks ...kernel.Check) kernel.Gate {
		return kernel.Gate{Kind: "check", Builtin: "fields", Fields: checks}
	}
	t.Run("pass leaves the result alone", func(t *testing.T) {
		r := factory.CheckResult{Gate: "g", Result: "pass"}
		if out := Fields(&r, gate(kernel.Check{Field: "title", Op: "present"}), nil, item); out != nil || r.Result != "pass" || len(r.Findings) != 0 {
			t.Fatalf("%q %+v", out, r)
		}
	})
	t.Run("reject cites the failing criteria", func(t *testing.T) {
		item := &factory.Item{Fields: map[string]string{"title": "one"}, Criteria: []factory.Criterion{{ID: "AC1", Text: "ok"}, {ID: "AC2"}}}
		r := factory.CheckResult{Gate: "g", Result: "pass"}
		out := Fields(&r, gate(kernel.Check{Field: "AC1", Op: "present"}, kernel.Check{Field: "AC2", Op: "present"}, kernel.Check{Field: "intent", Op: "present"}), nil, item)
		if len(out) == 0 || r.Result != "reject" || r.Exit != 1 || len(r.Findings) != 1 || r.Findings[0].ID != "g:fields" {
			t.Fatalf("%q %+v", out, r)
		}
		if got := strings.Join(r.Findings[0].Criteria, ","); got != "AC2" {
			t.Fatalf("criteria %q, want AC2", got)
		}
	})
	t.Run("shape checks apply", func(t *testing.T) {
		shape := &kernel.Shape{RequireCategory: true}
		r := factory.CheckResult{Gate: "g", Result: "pass"}
		Fields(&r, gate(), shape, item)
		if r.Result != "reject" {
			t.Fatalf("missing category accepted: %+v", r)
		}
	})
}

func TestReject(t *testing.T) {
	r := factory.CheckResult{Gate: "g", Result: "pass"}
	Reject(&r, 2, "fields", "bad")
	if r.Result != "reject" || r.Exit != 2 || len(r.Findings) != 1 || r.Findings[0].ID != "g:fields" || r.Findings[0].Text != "bad" {
		t.Fatalf("%+v", r)
	}
	Reject(&r, 3, "other", "worse")
	if r.Exit != 3 || len(r.Findings) != 1 || r.Findings[0].Text != "bad" {
		t.Fatalf("an existing finding was replaced: %+v", r)
	}
}

func TestCitedOnly(t *testing.T) {
	it := &factory.Item{Criteria: []factory.Criterion{{ID: "AC1"}}}
	r := factory.CheckResult{Findings: []factory.Finding{{ID: "a", Criteria: []string{"AC1", "AC9"}}, {ID: "b"}}}
	CitedOnly(&r, it)
	if got := r.Findings[0].Criteria; len(got) != 1 || got[0] != "AC1" || len(r.Findings[1].Criteria) != 0 {
		t.Fatalf("%+v", r.Findings)
	}
}

func TestDigest(t *testing.T) {
	g := kernel.Gate{Kind: "check", Builtin: "fields"}
	base := Digest("g", g, "", kernel.Scope{}, nil)
	if base == "" || base != Digest("g", g, "", kernel.Scope{}, nil) {
		t.Fatal("digest is empty or unstable")
	}
	g2 := g
	g2.Timeout = "1m"
	for name, d := range map[string]string{
		"name":    Digest("h", g, "", kernel.Scope{}, nil),
		"gate":    Digest("g", g2, "", kernel.Scope{}, nil),
		"command": Digest("g", g, "make", kernel.Scope{}, nil),
		"shape":   Digest("g", g, "", kernel.Scope{}, &kernel.Shape{Criteria: "AC"}),
	} {
		if d == base {
			t.Errorf("digest ignores %s", name)
		}
	}
}
