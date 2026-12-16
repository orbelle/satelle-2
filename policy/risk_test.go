package policy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const riskSatelle = "name = \"f\"\n"

// AC3, AC4: [selection] and [[selection.risk]] decode from agents.toml under
// the strict decoder, survive the JSON copy the hub and the state keep, and
// their rules match as written.
func TestSelectionRulesDecode(t *testing.T) {
	agents := `[selection]
escalate_on_rework = true
[[selection.risk]]
when = { member = "satelle-2-infra" }
risk = "high"
[[selection.risk]]
when = { tags_any = ["surface:kernel", "surface:hub"] }
risk = "high"
`
	p, err := LoadFiles(map[string][]byte{"satelle.toml": []byte(riskSatelle), "agents.toml": []byte(agents)}, "r1")
	if err != nil {
		t.Fatal(err)
	}
	var copied kernel.Process
	data, err := json.Marshal(p.Process)
	if err != nil || json.Unmarshal(data, &copied) != nil {
		t.Fatalf("json round trip: %v", err)
	}
	for where, proc := range map[string]kernel.Process{"toml": p.Process, "json": copied} {
		sel := proc.Selection
		if !sel.EscalateOnRework || len(sel.Risk) != 2 {
			t.Fatalf("%s: %+v", where, sel)
		}
		st := kernel.Station{Task: "code", Risk: "medium"}
		if eff := proc.EffectiveRisk(st, kernel.RiskSubject{Member: "satelle-2-infra"}); eff.Risk != "high" || eff.Source != "selection.risk[0]" {
			t.Errorf("%s: member rule: %+v", where, eff)
		}
		if eff := proc.EffectiveRisk(st, kernel.RiskSubject{Member: "satelle-2", Tags: []string{"surface:hub"}}); eff.Risk != "high" || eff.Source != "selection.risk[1]" {
			t.Errorf("%s: tags rule: %+v", where, eff)
		}
		if eff := proc.EffectiveRisk(st, kernel.RiskSubject{Member: "satelle-2", Tags: []string{"surface:cli"}}); eff.Risk != "medium" || eff.Source != "station" {
			t.Errorf("%s: unmatched: %+v", where, eff)
		}
	}
}

// AC7: a rule with an unknown when key or an unknown risk is a satelle
// validate error naming the file and the rule.
func TestSelectionRulesValidate(t *testing.T) {
	agents := `[[selection.risk]]
when = { member = "satelle-2-infra" }
risk = "high"
[[selection.risk]]
when = { surface = "kernel" }
risk = "high"
[[selection.risk]]
when = { category = "infra" }
risk = "extreme"
[[selection.risk]]
when = {}
risk = "high"
[[selection.risk]]
when = { tags_any = [1, 2] }
risk = "high"
`
	p, err := LoadFiles(map[string][]byte{"satelle.toml": []byte(riskSatelle), "agents.toml": []byte(agents)}, "r1")
	if err != nil {
		t.Fatal(err)
	}
	var errs []string
	for _, d := range p.Diagnose(kernel.Authority{}) {
		if d.Severity == kernel.SeverityError && strings.HasPrefix(d.Location, "selection.") {
			errs = append(errs, d.String())
			if d.File != ".satelle/agents.toml" {
				t.Errorf("file %q for %s", d.File, d.Location)
			}
		}
	}
	all := strings.Join(errs, "\n")
	for _, want := range []string{
		`selection.risk[1].when.surface`, `unknown when key "surface" in rule selection.risk[1]`,
		`selection.risk[2].risk`, `unknown risk "extreme" in rule selection.risk[2]`,
		`selection.risk[3].when`, `selection.risk[4].when.tags_any`,
		".satelle/agents.toml",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "selection.risk[0]") {
		t.Errorf("the valid rule was reported:\n%s", all)
	}
}
