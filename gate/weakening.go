package gate

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// The weakening builtin (SPEC 13) compares, per station of every workflow,
// the gate sets and modes of the applied policy with those of the
// revision's. Each gate removed, weakened or demoted is a finding naming
// workflow, station and gate. A constitution file added, changed or
// removed (SPEC 22.2 decision 5) is a finding too, naming the file: the
// text frames every agent, so it never changes on one reviewer's word.
// Weakening is a review matter, not a rejection: the check passes with its
// report as evidence, and a report with findings makes the review
// station's approval need a second reviewer (factory.WeakeningFindings).
const (
	WeakeningRemoved    = "gate-removed"
	WeakeningWeakened   = "gate-weakened"
	WeakeningDemoted    = "gate-demoted"
	WeakeningUnreadable = "policy-unreadable"
	ConstitutionChanged = "constitution-changed"
	PrincipalsChanged   = "principals-changed"
)

// Weakenings reports every gate of applied that candidate removes,
// weakens or demotes, in workflow, station and gate order, then every
// constitution file candidate adds, changes or removes, in file order. A
// gate added or strengthened is not reported.
func Weakenings(applied, candidate *policy.Policy) []factory.Finding {
	out := gateWeakenings(applied, candidate)
	out = append(out, constitutionChanges(applied, candidate)...)
	return append(out, principalChanges(applied, candidate)...)
}

func principalChanges(applied, candidate *policy.Policy) []factory.Finding {
	var out []factory.Finding
	names := slices.Sorted(maps.Keys(applied.Principals))
	for name := range candidate.Principals {
		if _, ok := applied.Principals[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		before, had := applied.Principals[name]
		after, has := candidate.Principals[name]
		location := ".satelle/satelle.toml:principals." + name
		switch {
		case !had:
			out = append(out, factory.Finding{ID: PrincipalsChanged, Location: location, Text: fmt.Sprintf("principal %s declared: %s with roles %s", name, after.Kind, strings.Join(after.Roles, ", "))})
		case !has:
			out = append(out, factory.Finding{ID: PrincipalsChanged, Location: location, Text: "principal " + name + " no longer declared"})
		case !reflect.DeepEqual(before, after):
			out = append(out, factory.Finding{ID: PrincipalsChanged, Location: location, Text: fmt.Sprintf("principal %s changed: %s with roles %s, was %s with roles %s", name, after.Kind, strings.Join(after.Roles, ", "), before.Kind, strings.Join(before.Roles, ", "))})
		}
	}
	return out
}

// constitutionChanges reports each constitution file (.satelle/constitution.md
// or .satelle/members/<member>/constitution.md) whose bytes differ between
// applied and candidate (by digest, so a change the parsed fields hide, such
// as a front matter comment or whitespace, still counts), or that only one
// of them carries.
func constitutionChanges(applied, candidate *policy.Policy) []factory.Finding {
	var out []factory.Finding
	names := slices.Sorted(maps.Keys(applied.Constitutions))
	for name := range candidate.Constitutions {
		if _, ok := applied.Constitutions[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		before, had := applied.Constitutions[name]
		after, has := candidate.Constitutions[name]
		file := ".satelle/" + name
		switch {
		case !had:
			out = append(out, factory.Finding{ID: ConstitutionChanged, Location: file, Text: "constitution " + file + " added"})
		case !has:
			out = append(out, factory.Finding{ID: ConstitutionChanged, Location: file, Text: "constitution " + file + " removed"})
		case before.Digest != after.Digest || before != after:
			out = append(out, factory.Finding{ID: ConstitutionChanged, Location: file, Text: "constitution " + file + " changed"})
		}
	}
	return out
}

// gateWeakenings is the gate half of Weakenings.
func gateWeakenings(applied, candidate *policy.Policy) []factory.Finding {
	var out []factory.Finding
	report := func(id, workflow, station, gate, text string) {
		out = append(out, factory.Finding{ID: id, Location: workflow + "/" + station + "/" + gate, Text: text})
	}
	for _, wf := range slices.Sorted(maps.Keys(applied.Workflows)) {
		oldFlow := applied.Workflows[wf]
		newFlow, flowKept := candidate.Workflows[wf]
		oldRoute, newRoute := factory.Route(oldFlow), factory.Route(newFlow)
		for _, sn := range slices.Sorted(maps.Keys(oldFlow.Stations)) {
			oldSt := oldFlow.Stations[sn]
			newSt, stationKept := newFlow.Stations[sn]
			// A station still declared but no longer on the route (its
			// workflow's start and next pointers bypass it) runs none of
			// its gates: as removed as a deleted station.
			bypassed := stationKept && slices.Contains(oldRoute, sn) && !slices.Contains(newRoute, sn)
			for _, gn := range oldSt.Gates {
				oldGate := applied.Gates[gn]
				newGate, declared := candidate.Gates[gn]
				switch {
				case !flowKept:
					report(WeakeningRemoved, wf, sn, gn, fmt.Sprintf("gate %s removed: workflow %s removed", gn, wf))
					continue
				case !stationKept:
					report(WeakeningRemoved, wf, sn, gn, fmt.Sprintf("gate %s removed: station %s/%s removed", gn, wf, sn))
					continue
				case bypassed:
					report(WeakeningRemoved, wf, sn, gn, fmt.Sprintf("gate %s removed: station %s/%s is no longer on the workflow's route", gn, wf, sn))
					continue
				case !slices.Contains(newSt.Gates, gn):
					report(WeakeningRemoved, wf, sn, gn, fmt.Sprintf("gate %s removed from station %s/%s", gn, wf, sn))
					continue
				case !declared:
					report(WeakeningRemoved, wf, sn, gn, fmt.Sprintf("gate %s is no longer declared in gates.toml", gn))
					continue
				}
				oldMode := kernel.EffectiveMode(applied.Mode, oldFlow.Mode, oldSt.Mode, oldGate.Mode)
				newMode := kernel.EffectiveMode(candidate.Mode, newFlow.Mode, newSt.Mode, newGate.Mode)
				if oldMode == kernel.Enforce && newMode != kernel.Enforce {
					report(WeakeningDemoted, wf, sn, gn, fmt.Sprintf("gate %s demoted from %s to %s", gn, oldMode, newMode))
				}
				if why := weakened(applied, candidate, oldFlow, newFlow, sn, gn, oldGate, newGate); len(why) > 0 {
					report(WeakeningWeakened, wf, sn, gn, fmt.Sprintf("gate %s weakened: %s", gn, strings.Join(why, "; ")))
				}
			}
		}
	}
	return out
}

// weakened lists how a kept gate checks less than before: another kind,
// builtin, command or rerun command (a command is not ordered by strength,
// so any change to what it runs is reported, and a rerun added can turn a
// rejection into a pass), a wider scope, fewer field predicates, or
// a lower threshold (a smaller panel, another roster, role, skill or
// combine rule).
func weakened(applied, candidate *policy.Policy, oldFlow, newFlow kernel.Flow, station, name string, o, n kernel.Gate) []string {
	var why []string
	changed := func(what, before, after string) {
		if before != after {
			why = append(why, fmt.Sprintf("%s %q -> %q", what, before, after))
		}
	}
	changed("kind", o.Kind, n.Kind)
	changed("builtin", o.Builtin, n.Builtin)
	changed("command", o.Command, n.Command)
	changed("rerun", o.Rerun, n.Rerun)
	var kept []string
	if o.Command != "" && o.Command == n.Command {
		kept = append(kept, o.Command)
	}
	if o.Rerun != "" && o.Rerun == n.Rerun && o.Rerun != o.Command {
		kept = append(kept, o.Rerun)
	}
	for _, command := range kept {
		for _, m := range slices.Sorted(maps.Keys(applied.Members)) {
			before, ok := applied.Members[m].Commands[command]
			if !ok {
				continue
			}
			changed("member "+m+" command "+command, before, candidate.Members[m].Commands[command])
		}
	}
	if o.Builtin == "scope" && n.Builtin == "scope" {
		if wider := widerScope(writerScope(oldFlow, station), writerScope(newFlow, station)); wider != "" {
			why = append(why, wider)
		}
	}
	for _, c := range o.Fields {
		if !slices.ContainsFunc(n.Fields, func(d kernel.Check) bool { return reflect.DeepEqual(c, d) }) {
			why = append(why, fmt.Sprintf("field predicate on %s removed or changed", c.Field))
		}
	}
	if o.Shape && !n.Shape {
		why = append(why, "shape = true dropped")
	}
	if o.Shape && n.Shape {
		oldShape, hadShape := applied.Shapes[oldFlow.Kind]
		newShape, hasShape := candidate.Shapes[newFlow.Kind]
		switch {
		case oldFlow.Kind != newFlow.Kind:
			why = append(why, fmt.Sprintf("shape of kind %q -> kind %q", oldFlow.Kind, newFlow.Kind))
		case hadShape && !hasShape:
			why = append(why, fmt.Sprintf("shape of kind %q removed", oldFlow.Kind))
		case hadShape:
			if looser := looserShape(oldShape, newShape); len(looser) > 0 {
				why = append(why, fmt.Sprintf("shape of kind %q looser: %s", oldFlow.Kind, strings.Join(looser, ", ")))
			}
		}
	}
	if max(1, n.Panel) < max(1, o.Panel) {
		why = append(why, fmt.Sprintf("panel %d -> %d", max(1, o.Panel), max(1, n.Panel)))
	}
	if o.Kind == "judge" || o.Kind == "approval" {
		oldSt, newSt := oldFlow.Stations[station], newFlow.Stations[station]
		og, oldRoster := applied.ReviewRoster(oldSt, o)
		ng, newRoster := candidate.ReviewRoster(newSt, n)
		if !slices.Equal(oldRoster, newRoster) {
			why = append(why, fmt.Sprintf("roster %q -> %q", oldRoster, newRoster))
		}
		changed("role", o.Role, n.Role)
		changed("combine", o.Combine, n.Combine)
		changed("skill", firstNonEmpty(og.Skill, oldSt.Skill), firstNonEmpty(ng.Skill, newSt.Skill))
	}
	return why
}

// looserShape lists how after checks an item less than before (the
// predicates kernel.Shape.Checks derives): a required section made
// optional or removed, a section's or criterion's expression changed or
// dropped, another criteria section, category no longer required, or an
// allowed category or tag list widened or removed. Empty: not looser.
func looserShape(before, after kernel.Shape) []string {
	var why []string
	sections := map[string]kernel.Section{}
	for _, sec := range after.Sections {
		sections[kernel.SectionField(sec.Heading)] = sec
	}
	for _, o := range before.Sections {
		n := sections[kernel.SectionField(o.Heading)]
		if o.Required && !n.Required {
			why = append(why, fmt.Sprintf("section %q no longer required", o.Heading))
		}
		if o.Matches != "" && n.Matches != o.Matches {
			why = append(why, fmt.Sprintf("section %q matches %q -> %q", o.Heading, o.Matches, n.Matches))
		}
	}
	if before.Criteria != "" && kernel.SectionField(after.Criteria) != kernel.SectionField(before.Criteria) {
		why = append(why, fmt.Sprintf("criteria section %q -> %q", before.Criteria, after.Criteria))
	}
	if before.Criterion != "" && after.Criterion != before.Criterion {
		why = append(why, fmt.Sprintf("criterion %q -> %q", before.Criterion, after.Criterion))
	}
	if before.RequireCategory && !after.RequireCategory {
		why = append(why, "require_category dropped")
	}
	wider := func(what string, before, after []string) {
		if len(before) == 0 {
			return
		}
		if len(after) == 0 {
			why = append(why, fmt.Sprintf("%s list removed (any allowed)", what))
			return
		}
		for _, v := range after {
			if !slices.Contains(before, v) {
				why = append(why, fmt.Sprintf("%s %q allowed", what, v))
			}
		}
	}
	wider("category", before.Categories, after.Categories)
	wider("tag", before.Tags, after.Tags)
	return why
}

// widerScope describes how after lets a writer touch more than before: a
// write glob added (or no write list, which allows every path), or a
// deny glob removed. Empty: not wider.
func widerScope(before, after kernel.Scope) string {
	var why []string
	if len(before.Write) > 0 {
		if len(after.Write) == 0 {
			why = append(why, "write list removed (every path allowed)")
		}
		for _, w := range after.Write {
			if !slices.Contains(before.Write, w) {
				why = append(why, fmt.Sprintf("write %q added", w))
			}
		}
	}
	for _, d := range before.Deny {
		if !slices.Contains(after.Deny, d) {
			why = append(why, fmt.Sprintf("deny %q removed", d))
		}
	}
	if len(why) == 0 {
		return ""
	}
	return "scope wider: " + strings.Join(why, ", ")
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// weakeningOutput runs the builtin on r's revision of repo against the
// applied policy and returns its report. It always passes: a revision
// whose policy cannot be read is itself a finding, since it may remove
// every gate (the validate gate rejects it on its own account).
func weakeningOutput(r *factory.CheckResult, applied *policy.Policy, repo string) []byte {
	candidate, err := policy.Load(repo, r.Revision)
	if err != nil {
		r.Findings = []factory.Finding{{ID: WeakeningUnreadable, Text: "the revision's policy cannot be read, so its gates cannot be compared: " + err.Error()}}
	} else {
		r.Findings = Weakenings(applied, candidate)
	}
	var out bytes.Buffer
	for _, f := range r.Findings {
		if f.Location != "" {
			fmt.Fprintf(&out, "%s %s: %s\n", f.ID, f.Location, f.Text)
		} else {
			fmt.Fprintf(&out, "%s: %s\n", f.ID, f.Text)
		}
	}
	return out.Bytes()
}

// SecondApprovals names the approval gates of station that need a second
// approval when a weakening check on an earlier station of flow's route
// reports findings (satelle validate --plan lists them).
func SecondApprovals(gates map[string]kernel.Gate, flow kernel.Flow, station string) []string {
	weakening := false
	for _, at := range factory.Route(flow) {
		if at == station {
			break
		}
		for _, name := range flow.Stations[at].Gates {
			if g := gates[name]; g.Kind == "check" && g.Builtin == "weakening" {
				weakening = true
			}
		}
	}
	if !weakening {
		return nil
	}
	var out []string
	for _, name := range flow.Stations[station].Gates {
		if g := gates[name]; g.Kind == "approval" && g.Panel < factory.SecondApproval {
			out = append(out, name)
		}
	}
	return out
}
