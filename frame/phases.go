package frame

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func PhaseLines(p factory.Phases) []string {
	out := []string{fmt.Sprintf("time per station over the last %s (%s to %s): %d stories done, lead time %s, rounds median %s p90 %s",
		p.Window, p.From, p.To, p.Done, spreadText(p.Lead), number(p.Rounds.Median), number(p.Rounds.P90))}
	if totals := phaseTotals(p.Totals); totals != "" {
		out = append(out, "  minutes per phase over the done stories: "+totals)
	}
	if len(p.Stations) == 0 {
		out = append(out, "  no station visit ended in the window")
	}
	for _, st := range p.Stations {
		line := fmt.Sprintf("  %s/%s (%s, %d visits): %s %s",
			st.Workflow, st.Station, cmp.Or(st.Kind, factory.StationWait), st.Visits, st.WaitLabel, spreadText(st.Wait))
		if st.Kind != factory.StationWait {
			line += fmt.Sprintf("; %s %s", st.WorkLabel, spreadText(st.Work))
		}
		out = append(out, line)
	}
	out = append(out, "slowest stories (lead time, rounds, minutes per phase):")
	if len(p.Slowest) == 0 {
		out = append(out, "  no story was done in the window")
	}
	for _, sp := range p.Slowest {
		line := fmt.Sprintf("  %s %s min, %d rounds: %s", sp.ID, number(sp.LeadMinutes), sp.Rounds, cmp.Or(phaseTotals(sp.Phases), "-"))
		if sp.Title != "" {
			line += " \"" + sp.Title + "\""
		}
		out = append(out, line)
	}
	out = append(out, "returns to rework by gate and finding:")
	if len(p.Returns) == 0 {
		out = append(out, "  none")
	}
	for _, r := range p.Returns {
		out = append(out, fmt.Sprintf("  %s %s: %d", r.Gate, r.Finding, r.Count))
	}
	return out
}

func FlowLimitLine(b factory.FlowBreach) string {
	line := b.Line()
	if b.At != "" {
		line += " (recorded " + b.At + ")"
	}
	return line
}

func spreadText(s factory.Spread) string {
	if s.Count == 0 {
		return "-"
	}
	return fmt.Sprintf("median %s p90 %s total %s min", number(s.MedianMinutes), number(s.P90Minutes), number(s.TotalMinutes))
}

func phaseTotals(m map[string]float64) string {
	var parts []string
	for _, ph := range factory.PhaseOrder {
		if v, ok := m[ph]; ok {
			parts = append(parts, fmt.Sprintf("%s %s", ph, number(v)))
		}
	}
	return strings.Join(parts, ", ")
}

func number(x float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", x), ".0")
}
