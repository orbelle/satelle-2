package kernel

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const (
	AssessKind = "assess"

	MomentRaise    = "raise"
	MomentApproval = "approval"

	AtRaiseReturn     = "return"
	AtRaiseProceed    = "proceed"
	AtApprovalProceed = "proceed"
	AtApprovalAndon   = "andon"

	AssessmentSource = "assessment"
)

type FlowRisk struct {
	Levels map[string]RiskLevel `toml:"levels" json:",omitempty"`
}

type RiskLevel struct {
	AtRaise    string `toml:"at_raise" json:",omitempty"`
	AtApproval string `toml:"at_approval" json:",omitempty"`
	Request    string `toml:"request" json:",omitempty"`
	Selection  string `toml:"selection" json:",omitempty"`
}

func (f Flow) Level(level string) (RiskLevel, bool) {
	l, ok := f.Risk.Levels[level]
	return l, ok
}

type SkillRisk struct {
	Levels  []string `toml:"levels"`
	Factors []string `toml:"factors"`
	Paths   string   `toml:"paths"`
}

func (r SkillRisk) Declares() bool { return len(r.Levels) > 0 }

func (r SkillRisk) Highest() string {
	if len(r.Levels) == 0 {
		return ""
	}
	return r.Levels[len(r.Levels)-1]
}

func (r SkillRisk) Rank(level string) int { return slices.Index(r.Levels, level) }

func ParseSkillRisk(skill string) (SkillRisk, error) {
	s, ok := strings.CutPrefix(strings.ReplaceAll(skill, "\r\n", "\n"), "+++\n")
	if !ok {
		return SkillRisk{}, nil
	}
	front, _, ok := strings.Cut(s+"\n", "\n+++\n")
	if !ok {
		return SkillRisk{}, errors.New("unterminated skill front matter")
	}
	var r SkillRisk
	if err := toml.Unmarshal([]byte(front), &r); err != nil {
		return SkillRisk{}, err
	}
	seen := map[string]bool{}
	for _, l := range r.Levels {
		if !ValidLabel(l) || seen[l] {
			return SkillRisk{}, fmt.Errorf("level %q must be a plain name, declared once", l)
		}
		seen[l] = true
	}
	seen = map[string]bool{}
	for _, f := range r.Factors {
		if !ValidLabel(f) || seen[f] || f == "RISK" || f == "FINDING" {
			return SkillRisk{}, fmt.Errorf("factor %q must be a plain name, declared once", f)
		}
		seen[f] = true
	}
	return r, nil
}

func (p Process) AssessGate(f Flow) (string, Gate, bool) {
	for _, name := range f.Stations[f.Start].Gates {
		if g := p.Gates[name]; g.Kind == AssessKind {
			return name, g, true
		}
	}
	return "", Gate{}, false
}

func (p Process) PerformerFamilies(f Flow) map[string]bool {
	out := map[string]bool{}
	for _, name := range names(f.Stations) {
		st := f.Stations[name]
		if !st.Performed() {
			continue
		}
		for _, agent := range p.Performers(st) {
			out[p.Agents[agent].Family] = true
			for _, b := range p.Agents[agent].Backup {
				out[p.Agents[b].Family] = true
			}
		}
	}
	delete(out, "")
	return out
}

func (p Process) AssessCandidates(f Flow, roster []string, raiser string) (entries []string, backupOf map[string]string, excluded map[string]string) {
	families := p.PerformerFamilies(f)
	all, backups := p.RosterWithBackups(roster)
	backupOf, excluded = map[string]string{}, map[string]string{}
	for _, agent := range all {
		family := p.Agents[agent].Family
		switch {
		case family == "" || families[family]:
			excluded[agent] = "performer or unknown family"
		case raiser != "" && family == raiser:
			excluded[agent] = "the raising agent's family"
		default:
			entries = append(entries, agent)
			if of := backups[agent]; of != "" {
				backupOf[agent] = of
			}
		}
	}
	return entries, backupOf, excluded
}

func (p Process) diagnoseAssess(file string, f Flow) Diagnostics {
	var out Diagnostics
	for _, name := range names(f.Stations) {
		for _, gName := range f.Stations[name].Gates {
			g, ok := p.Gates[gName]
			if !ok || g.Kind != AssessKind {
				continue
			}
			loc := "stations." + name + ".gates"
			if name != f.Start {
				out = append(out, diagnostic(file, loc, fmt.Sprintf("assess gate %q is declared at %s, not at the start station %s", gName, name, f.Start),
					"a story is assessed only once, when it is raised, before it is placed", "declare the assess gate at the start station beside its shape gate"))
				continue
			}
			entries, _, _ := p.AssessCandidates(f, p.Rosters[g.Roster], "")
			if len(entries) == 0 {
				out = append(out, diagnostic(file, loc, fmt.Sprintf("assess gate %q: roster %q has no entry of a family other than every performer family workflow %q can dispatch (%s)",
					gName, g.Roster, f.Name, strings.Join(slices.Sorted(maps.Keys(p.PerformerFamilies(f))), ", ")),
					"no cold judge independent of the performers can assess a story", "add an agent of another family to roster "+g.Roster))
			}
		}
	}
	for _, level := range names(f.Risk.Levels) {
		l, loc := f.Risk.Levels[level], "risk.levels."+level
		if !ValidLabel(level) {
			out = append(out, diagnostic(file, loc, fmt.Sprintf("level %q must be a plain name", level), "no assessment can record it", "use a plain name such as normal or high"))
		}
		switch l.AtRaise {
		case "", AtRaiseReturn, AtRaiseProceed:
		default:
			out = append(out, diagnostic(file, loc+".at_raise", fmt.Sprintf("unknown at_raise %q", l.AtRaise), "a story assessed at this level has no action", "use return or proceed"))
		}
		switch l.AtApproval {
		case "", AtApprovalProceed:
		case AtApprovalAndon:
			pol, ok := p.Policies[l.Request]
			if !ok || pol.Mode != "approval" {
				out = append(out, diagnostic(file, loc+".request", fmt.Sprintf("at_approval = \"andon\" needs request naming a requests policy of mode approval, not %q", l.Request),
					"no Andon request can be opened for an approval at this level", "name a policy of mode approval declared in requests.toml"))
			}
		default:
			out = append(out, diagnostic(file, loc+".at_approval", fmt.Sprintf("unknown at_approval %q", l.AtApproval), "an approval at this level has no action", "use proceed or andon"))
		}
		if l.Selection != "" && Level(l.Selection, "") < 0 {
			out = append(out, diagnostic(file, loc+".selection", fmt.Sprintf("unknown selection risk %q", l.Selection), "the level cannot raise the effective risk", "use low, medium or high"))
		}
	}
	return out
}
