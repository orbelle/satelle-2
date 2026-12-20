package factory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OriginQuarantine = "quarantine"
	OpQuarantine     = "test.quarantined"
)

type Quarantine struct {
	Package string `json:"package"`
	Test    string `json:"test"`
	Fix     string `json:"fix"`
}

func quarantineSource(pkg, test string) string {
	return OriginQuarantine + " " + pkg + " " + test
}

func (s *State) Quarantined(member string) []Quarantine {
	var out []Quarantine
	for _, it := range s.Items {
		if it.Kind != StoryKind || it.Member != member || it.Done || it.Cancelled || it.Fields["origin"] != OriginQuarantine {
			continue
		}
		parts := strings.Fields(it.Source)
		if len(parts) != 3 || parts[0] != OriginQuarantine {
			continue
		}
		out = append(out, Quarantine{Package: parts[1], Test: parts[2], Fix: it.ID})
	}
	slices.SortFunc(out, func(a, b Quarantine) int {
		return strings.Compare(a.Package+" "+a.Test+" "+a.Fix, b.Package+" "+b.Test+" "+b.Fix)
	})
	return out
}

func (s *State) openFix(member, pkg, test string) string {
	for _, q := range s.Quarantined(member) {
		if q.Package == pkg && q.Test == test {
			return q.Fix
		}
	}
	return ""
}

func (s *State) quarantine(src *Item, r *CheckResult) error {
	if !slices.ContainsFunc(r.Findings, func(f Finding) bool { return f.Quarantined }) {
		return nil
	}
	r.Findings = slices.Clone(r.Findings)
	for i := range r.Findings {
		f := &r.Findings[i]
		if !f.Quarantined || f.Fix != "" {
			continue
		}
		if f.Test == "" || f.Location == "" || strings.ContainsAny(f.Location+f.Test, " \t\n") {
			return fmt.Errorf("gate %s: a quarantined test names its package and test", r.Gate)
		}
		if f.Fix = s.openFix(src.Member, f.Location, f.Test); f.Fix != "" {
			continue
		}
		raised, err := s.raiseStory("satelle", quarantineFix(s.Policy.Shapes[src.Kind], src, r, *f), src.Workflow)
		if err != nil {
			return err
		}
		f.Fix = raised.ID
		s.record("satelle", OpQuarantine, src.ID, src.Station, mustJSON(map[string]any{
			"story": raised.ID, "package": f.Location, "test": f.Test, "gate": r.Gate,
			"revision": r.Revision, "base": r.Base, "output": r.Output}))
	}
	return nil
}

func quarantineFix(shape kernel.Shape, src *Item, r *CheckResult, f Finding) StoryFile {
	var body strings.Builder
	for _, section := range shape.Sections {
		if section.Required && kernel.SectionField(section.Heading) != kernel.SectionField(shape.Criteria) {
			fmt.Fprintf(&body, "## %s\n", section.Heading)
			break
		}
	}
	fmt.Fprintf(&body, "As a maintainer, I want the test %s in %s to pass on main again, which failed at gate %s on %s (revision %s) and again on its base %s, so that the gate runs it for every story once more instead of skipping it in quarantine.\n",
		f.Test, f.Location, r.Gate, src.ID, r.Revision, r.Base)
	fmt.Fprintf(&body, "\n~~~\n%s\n~~~\n", strings.ReplaceAll(f.Text, "~~~", "~ ~ ~"))
	if shape.Criteria != "" {
		fmt.Fprintf(&body, "\n## %s\n", shape.Criteria)
	}
	fmt.Fprintf(&body, "1. Given the test %s in %s on main, when it runs, then it passes.\n", f.Test, f.Location)
	text := strings.TrimSpace(body.String())
	return StoryFile{Title: "Quarantined test fails on main: " + f.Test + " in " + f.Location, Origin: OriginQuarantine,
		Workflow: src.Workflow, Member: src.Member, Category: src.Category, Tags: []string{OriginQuarantine},
		Source: quarantineSource(f.Location, f.Test), Body: text, Sections: parseSections(text)}
}
