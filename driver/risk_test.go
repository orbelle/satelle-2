package driver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// riskPool is the pool of SPEC 22.3 decision 1: one harness, two models.
func riskPool() *kernel.Process {
	p := &kernel.Process{}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {}, "satelle-2-infra": {}}
	p.Agents = map[string]kernel.Agent{
		"claude-sonnet": {Harness: "claude", Family: "anthropic", Cost: "medium", SuitedTo: []string{"code"}, MaxRisk: "medium", Launch: []string{"claude"}},
		"claude-opus":   {Harness: "claude", Family: "anthropic", Cost: "high", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"claude"}},
	}
	p.Workflows = map[string]kernel.Flow{"delivery": riskFlow()}
	return p
}

func riskFlow() kernel.Flow {
	return kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Risk: "medium", Worktree: true, Failure: "code", Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Failure: "code", Next: "approval"},
		"approval": {Gates: []string{"approve"}, Failure: "code", Next: "done"},
		"pinned":   {Role: "developer", Agent: "claude-sonnet", Risk: "medium", Worktree: true, Next: "done"},
		"done":     {Terminal: true},
	}}
}

func riskState() *factory.State {
	return &factory.State{Authority: kernel.Authority{
		"claude-sonnet": {Roles: []string{"developer"}}, "claude-opus": {Roles: []string{"developer"}}}}
}

func everywhere([]string) bool { return true }

func selectAt(p *kernel.Process, it *factory.Item) Selection {
	flow := p.Workflows["delivery"]
	sel, st := SelectItem(p, riskState(), it, flow.Stations[it.Station], nil, everywhere, nil)
	if st.Risk != sel.Risk {
		panic("the station handed on is not at the effective risk")
	}
	return sel
}

func story(member string, tags ...string) *factory.Item {
	return &factory.Item{ID: "sto_12345678", Kind: "story", Member: member, Station: "code", Workflow: "delivery", Tags: tags}
}

// AC1, AC2: the story's own risk raises the effective risk, and
// agent.selected records it with its source (through a real claim, as the
// driver's dispatch records it).
func TestEffectiveRiskChoosesTheModel(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude-sonnet", "claude-opus"} {
		if err := f.AddPrincipal("bob", agent, kernel.Principal{Roles: []string{"developer"}}); err != nil {
			t.Fatal(err)
		}
	}
	p := riskPool()
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return *p, revA, nil }); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, risk, chosen, effective, from string
	}{
		{"AC1 no story risk", "", "claude-sonnet", "medium", "station"},
		{"AC2 story risk high", "high", "claude-opus", "high", "story"},
	} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: c.name, Risk: c.risk, Body: "## Intent\nwork\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		it := s.Items[r.ID]
		flow := p.Workflows[it.Workflow]
		sel, _ := SelectItem(p, s, it, flow.Stations[it.Station], nil, everywhere, nil)
		if sel.Chosen != c.chosen || sel.Risk != c.effective || sel.RiskFrom != c.from {
			t.Fatalf("%s: chose %q at %q from %q (%s)", c.name, sel.Chosen, sel.Risk, sel.RiskFrom, sel.Why)
		}
		evidence, _ := json.Marshal(sel)
		if _, err := f.Claim(sel.Principal, factory.Claim{Item: it.ID, Selection: string(evidence)}); err != nil {
			t.Fatal(err)
		}
		s, _ = f.Snapshot()
		var rec struct {
			Chosen, Risk string
			RiskFrom     string            `json:"risk_from"`
			RiskParts    []kernel.RiskPart `json:"risk_parts"`
		}
		var found bool
		for _, e := range s.Events {
			if e.Operation == factory.OpSelected && e.Subject == it.ID {
				found = json.Unmarshal([]byte(e.Evidence), &rec) == nil
			}
		}
		if !found || rec.Chosen != c.chosen || rec.Risk != c.effective || rec.RiskFrom != c.from || rec.RiskParts[0] != (kernel.RiskPart{Source: "station", Risk: "medium"}) {
			t.Fatalf("%s: agent.selected %+v", c.name, rec)
		}
	}
}

// AC3: a rule on the member makes every story of that member high, and the
// record names the rule by its index.
func TestRiskRuleByMember(t *testing.T) {
	p := riskPool()
	p.Selection.Risk = []kernel.RiskRule{
		{When: map[string]any{"category": "docs"}, Risk: "low"},
		{When: map[string]any{"member": "satelle-2-infra"}, Risk: "high"},
	}
	for _, tags := range [][]string{nil, {"surface:cli"}} {
		sel := selectAt(p, story("satelle-2-infra", tags...))
		if sel.Chosen != "claude-opus" || sel.Risk != "high" || sel.RiskFrom != "selection.risk[1]" {
			t.Fatalf("infra story: %+v", sel)
		}
		if !strings.Contains(mustMarshal(sel), `{"source":"selection.risk[1]","risk":"high"}`) {
			t.Fatalf("rule part not recorded: %s", mustMarshal(sel))
		}
	}
	if sel := selectAt(p, story("self")); sel.Chosen != "claude-sonnet" || sel.Risk != "medium" {
		t.Fatalf("another member's story: %+v", sel)
	}
}

// AC4: a rule on tags_any raises a story carrying one of the tags; a story
// without it is unaffected.
func TestRiskRuleByTags(t *testing.T) {
	p := riskPool()
	p.Selection.Risk = []kernel.RiskRule{{When: map[string]any{"tags_any": []any{"surface:kernel", "surface:hub"}}, Risk: "high"}}
	if sel := selectAt(p, story("self", "surface:cli", "surface:kernel")); sel.Chosen != "claude-opus" || sel.Risk != "high" || sel.RiskFrom != "selection.risk[0]" {
		t.Fatalf("tagged story: %+v", sel)
	}
	if sel := selectAt(p, story("self", "surface:cli")); sel.Chosen != "claude-sonnet" || sel.Risk != "medium" || sel.RiskFrom != "station" {
		t.Fatalf("untagged story: %+v", sel)
	}
	// Every condition of a rule must hold.
	p.Selection.Risk[0].When["member"] = "satelle-2-infra"
	if sel := selectAt(p, story("self", "surface:kernel")); sel.Risk != "medium" {
		t.Fatalf("a rule matched with one condition failing: %+v", sel)
	}
}

// AC5: nothing lowers the effective risk below the station's.
func TestStoryRiskNeverLowersTheStation(t *testing.T) {
	p := riskPool()
	it := story("self")
	it.Risk = "low"
	p.Selection.Risk = []kernel.RiskRule{{When: map[string]any{"member": "self"}, Risk: "low"}}
	sel := selectAt(p, it)
	if sel.Risk != "medium" || sel.RiskFrom != "station" || sel.Chosen != "claude-sonnet" {
		t.Fatalf("lowered: %+v", sel)
	}
	if len(sel.RiskParts) != 3 || sel.RiskParts[1] != (kernel.RiskPart{Source: "story", Risk: "low"}) {
		t.Fatalf("parts: %+v", sel.RiskParts)
	}
}

// AC6: with escalate_on_rework, a story returned once from approval to code
// is next dispatched at code one level higher, up to high; a story never
// rejected is unaffected, and without the setting nothing escalates.
func TestEscalateOnRework(t *testing.T) {
	p := riskPool()
	never := story("self")
	returned := story("self")
	returned.Rejections = map[string]int{"approval": 1}
	if sel := selectAt(p, returned); sel.Risk != "medium" {
		t.Fatalf("escalated without escalate_on_rework: %+v", sel)
	}
	p.Selection.EscalateOnRework = true
	if sel := selectAt(p, never); sel.Risk != "medium" || sel.Chosen != "claude-sonnet" || sel.RiskFrom != "station" {
		t.Fatalf("a story never rejected: %+v", sel)
	}
	sel := selectAt(p, returned)
	if sel.Risk != "high" || sel.Chosen != "claude-opus" || sel.RiskFrom != "station + rework" ||
		sel.RiskParts[len(sel.RiskParts)-1] != (kernel.RiskPart{Source: "rework", Levels: 1}) {
		t.Fatalf("returned once: %+v", sel)
	}
	// Up to high, from a low station: one level per rejected round.
	flow := riskFlow()
	low := flow.Stations["code"]
	low.Risk = "low"
	for rounds, want := range map[int]string{0: "low", 1: "medium", 2: "high", 5: "high"} {
		it := story("self")
		it.Rejections = map[string]int{"approval": rounds}
		if got := RiskFor(p, flow, it, low).Risk; got != want {
			t.Errorf("%d rounds: %s, want %s", rounds, got, want)
		}
	}
	// Rounds that returned the story elsewhere, or rejections at a station
	// that returns to another, do not count at code.
	flow.Stations["unit"] = kernel.Station{Gates: []string{"unit"}, Failure: "backlog", Next: "approval"}
	other := story("self")
	other.Rejections = map[string]int{"unit": 2}
	if got := Reworks(flow, other, "code"); got != 0 {
		t.Fatalf("rounds returning elsewhere counted: %d", got)
	}
	other.Rejections["code"] = 1 // code's own gates return it to code
	if got := Reworks(flow, other, "code"); got != 1 {
		t.Fatalf("code's own round: %d", got)
	}
}

// AC8: a pinned agent stands and the effective risk is recorded; a pinned
// agent whose max_risk is below it is a wait with that reason.
func TestPinnedAgentAtTheEffectiveRisk(t *testing.T) {
	p := riskPool()
	it := story("self")
	it.Station = "pinned"
	sel := selectAt(p, it)
	if sel.Chosen != "claude-sonnet" || sel.Pinned != "claude-sonnet" || sel.Why != "pinned by the station" || sel.Risk != "medium" || sel.RiskFrom != "station" {
		t.Fatalf("pinned: %+v", sel)
	}
	it.Risk = "high"
	sel = selectAt(p, it)
	if sel.Chosen != "" || sel.Risk != "high" || sel.RiskFrom != "story" ||
		!strings.Contains(sel.Why, "claude-sonnet: max_risk medium is below the effective risk high") || len(sel.Candidates) != 1 {
		t.Fatalf("pinned below the effective risk: %+v", sel)
	}
	if _, cooling := sel.Unavailable(); cooling {
		t.Fatal("a risk wait was read as an unavailable agent")
	}
}

func mustMarshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
