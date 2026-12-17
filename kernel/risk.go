package kernel

import (
	"fmt"
	"slices"
	"strings"
)

// Effective risk (SPEC 22.3 decision 1): a station declares a risk, a story
// may declare its own, and agents.toml [[selection.risk]] rules raise it by
// the item's member, category, kind or tags. The effective risk is the
// highest of these; with [selection] escalate_on_rework each rejected round
// that returned the item to the station raises it one more level, up to
// high. Nothing lowers it below the station's. Selection then runs at the
// effective risk, so the model follows the risk.

// SelectionRules is the [selection] table of agents.toml.
type SelectionRules struct {
	// EscalateOnRework raises the effective risk at a station one level for
	// each rejected round that returned the item there (up to high).
	EscalateOnRework bool `toml:"escalate_on_rework" json:",omitempty"`
	// Risk is [[selection.risk]]: rules that raise an item's risk.
	Risk []RiskRule `toml:"risk" json:",omitempty"`
}

// RiskRule raises the effective risk of every item its When matches to
// Risk. When is a table of conditions, all of which must hold: member,
// category and kind (a name, or a list of names any of which matches) and
// tags_any (a list of tags, any of which the item carries). It is decoded as
// a table so that satelle validate can name an unknown key with its rule.
type RiskRule struct {
	When map[string]any `toml:"when"`
	Risk string         `toml:"risk"`
}

// RiskWhenKeys are the conditions a [[selection.risk]] when may use.
var RiskWhenKeys = []string{"member", "category", "kind", "tags_any"}

// RiskSubject is what the effective risk is computed from, besides the
// station: the item's labels, its own declared risk and how many rejected
// rounds returned it to the station.
type RiskSubject struct {
	Member, Category, Kind string
	Tags                   []string
	// Risk is the story's own risk (front matter), "" when it declares none.
	Risk string
	// Reworks counts the rejected rounds that returned the item to the
	// station being dispatched.
	Reworks  int
	Assessed string
}

// RiskPart is one contribution to an effective risk: its source (station,
// story, selection.risk[N] or rework) and the risk it asks for, or for
// rework the levels it added.
type RiskPart struct {
	Source string `json:"source"`
	Risk   string `json:"risk,omitempty"`
	Levels int    `json:"levels,omitempty"`
}

// EffectiveRisk is the risk a station is dispatched at for an item, the
// source that set it ("station", "story", "selection.risk[N]", each with
// " + rework" when escalation raised it) and every part considered.
type EffectiveRisk struct {
	Risk   string
	Source string
	Parts  []RiskPart
}

// RiskSource names rule i of [[selection.risk]] as the record shows it.
func RiskSource(i int) string { return fmt.Sprintf("selection.risk[%d]", i) }

// EffectiveRisk computes the risk station st is dispatched at for sub. The
// station's part comes first, so a tie keeps the station as the source; a
// value that is not a risk (refused by validation and intake) is ignored.
func (p Process) EffectiveRisk(st Station, sub RiskSubject) EffectiveRisk {
	station := orDefault(st.Risk, "low")
	if Level(station, "low") < 0 {
		station = "low"
	}
	out := EffectiveRisk{Risk: station, Source: "station", Parts: []RiskPart{{Source: "station", Risk: station}}}
	raise := func(source, risk string) {
		if Level(risk, "") < 0 {
			return
		}
		out.Parts = append(out.Parts, RiskPart{Source: source, Risk: risk})
		if Level(risk, "") > Level(out.Risk, "") {
			out.Risk, out.Source = risk, source
		}
	}
	if sub.Risk != "" {
		raise("story", sub.Risk)
	}
	if sub.Assessed != "" {
		raise(AssessmentSource, sub.Assessed)
	}
	for i, r := range p.Selection.Risk {
		if r.Matches(sub) {
			raise(RiskSource(i), r.Risk)
		}
	}
	if p.Selection.EscalateOnRework && sub.Reworks > 0 {
		base := Level(out.Risk, "")
		levels := min(sub.Reworks, len(Levels)-1-base)
		if levels > 0 {
			out.Parts = append(out.Parts, RiskPart{Source: "rework", Levels: levels})
			out.Risk = Levels[base+levels]
			out.Source += " + rework"
		}
	}
	return out
}

// Matches reports whether every condition of the rule holds for sub. A rule
// with no condition, or one validation refuses, matches nothing.
func (r RiskRule) Matches(sub RiskSubject) bool {
	if len(r.When) == 0 {
		return false
	}
	for key, v := range r.When {
		list, ok := nameList(v)
		if !ok {
			return false
		}
		var hit bool
		switch key {
		case "member":
			hit = slices.Contains(list, sub.Member)
		case "category":
			hit = slices.Contains(list, sub.Category)
		case "kind":
			hit = slices.Contains(list, sub.Kind)
		case "tags_any":
			hit = slices.ContainsFunc(list, func(tag string) bool { return slices.Contains(sub.Tags, tag) })
		}
		if !hit {
			return false
		}
	}
	return true
}

// nameList reads a condition's value: a non-empty name or a non-empty list
// of non-empty names (decoded from TOML or copied through JSON).
func nameList(v any) ([]string, bool) {
	switch t := v.(type) {
	case string:
		return []string{t}, t != ""
	case []string:
		return t, len(t) > 0 && !slices.Contains(t, "")
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			s, ok := x.(string)
			if !ok || s == "" {
				return nil, false
			}
			out = append(out, s)
		}
		return out, len(out) > 0
	}
	return nil, false
}

// diagnoseRiskRules checks [selection]: each [[selection.risk]] rule needs a
// known risk and a non-empty when of known keys with names as values.
func (p Process) diagnoseRiskRules() Diagnostics {
	var out Diagnostics
	for i, r := range p.Selection.Risk {
		loc := RiskSource(i)
		if Level(r.Risk, "") < 0 {
			out = append(out, diagnostic(agentFile, loc+".risk", fmt.Sprintf("unknown risk %q in rule %s", r.Risk, loc), "the rule cannot raise an item's risk", "use low, medium or high"))
		}
		if len(r.When) == 0 {
			out = append(out, diagnostic(agentFile, loc+".when", fmt.Sprintf("rule %s has no when conditions", loc), "the rule matches no item", "give when one or more of "+strings.Join(RiskWhenKeys, ", ")))
		}
		for _, key := range names(r.When) {
			if !slices.Contains(RiskWhenKeys, key) {
				out = append(out, diagnostic(agentFile, loc+".when."+key, fmt.Sprintf("unknown when key %q in rule %s", key, loc), "the rule matches no item", "use "+strings.Join(RiskWhenKeys, ", ")))
				continue
			}
			if _, ok := nameList(r.When[key]); !ok {
				out = append(out, diagnostic(agentFile, loc+".when."+key, fmt.Sprintf("when.%s in rule %s must be a name or a list of names", key, loc), "the rule matches no item", "give a non-empty name, or a list of them"))
			}
		}
	}
	return out
}
