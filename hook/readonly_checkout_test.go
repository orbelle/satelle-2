package hook

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3AWriteInARecordsStationCheckoutIsRefusedWithTheRuleNamed(t *testing.T) {
	r := newRepo(t)
	r.apply()
	h := &handler{Env: r.env}
	p := h.policy().p
	flow := p.Workflows["delivery"]
	stations := map[string]kernel.Station{}
	for name, st := range flow.Stations {
		stations[name] = st
	}
	stations["plan"] = kernel.Station{Agent: "claude", Role: "developer", Outputs: []string{"plan"}, Next: "code"}
	flow.Stations = stations
	p.Workflows = map[string]kernel.Flow{"delivery": flow}
	it := &factory.Item{ID: "sto_00000000", Kind: "story", Workflow: "delivery", Station: "plan"}
	for _, path := range []string{"src/a.go", "plan.md", "README.md"} {
		got := Decide(r.root, r.root, filepath.Join(r.root, path), Bound{Item: it}, p)
		if got == nil || got.Rule != RuleReadOnlyCheckout || got.Path != path {
			t.Fatalf("%s: got %+v, want rule %s", path, got, RuleReadOnlyCheckout)
		}
		if text := got.Text(); !strings.Contains(text, "rule read-only-checkout") || !strings.Contains(text, "satelle attach") {
			t.Fatalf("%s: the refusal does not name its rule and what to do instead: %s", path, text)
		}
	}
	it.Station = "code"
	if got := Decide(r.root, r.root, filepath.Join(r.root, "src", "a.go"), Bound{Item: it}, p); got != nil {
		t.Fatalf("a worktree station's in-scope write is refused: %+v", got)
	}
}

func TestAC3BAShellWriteInARecordsStationCheckoutIsFlaggedWithTheRuleNamed(t *testing.T) {
	r := newRepo(t)
	r.apply()
	h := &handler{Env: r.env}
	h.Root = r.root
	pol := h.policy()
	flow := pol.p.Workflows["delivery"]
	stations := map[string]kernel.Station{}
	for name, st := range flow.Stations {
		stations[name] = st
	}
	stations["plan"] = kernel.Station{Agent: "claude", Role: "developer", Outputs: []string{"plan"}, Next: "code"}
	flow.Stations = stations
	pol.p.Workflows = map[string]kernel.Flow{"delivery": flow}
	h.b = Bound{Item: &factory.Item{ID: "sto_00000000", Kind: "story", Workflow: "delivery", Station: "plan"}}
	write(t, filepath.Join(r.root, "src", "shell.go"), "package x\n")
	hits, err := h.tripwireHits(pol)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range hits {
		if x.Path == "src/" || x.Path == "src/shell.go" {
			found = x.Rule == RuleReadOnlyCheckout && strings.Contains(x.Reason, "writes no file")
		}
	}
	if !found {
		t.Fatalf("a shell write in the read checkout is not flagged %s: %+v", RuleReadOnlyCheckout, hits)
	}
}
