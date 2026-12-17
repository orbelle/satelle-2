package kernel

import (
	"fmt"
	"slices"
	"strings"
)

// Backup agents (SPEC 22.3 decisions 3 and 4): an agent may name others of
// the pool, in order, that stand in for it while it cools. Only the
// selected agent's own list is followed, so two agents may name each other
// without a loop, and everything a selection can fall back to is one line
// of agents.toml.

// SpendPaid marks an agent whose use is paid (Agent.Spend).
const SpendPaid = "paid"

// RosterWithBackups is a review roster with each entry followed in place
// by its declared backups (SPEC 12.2): entries in order, each agent once
// (its first place wins), and backupOf mapping each backup placed after an
// entry to that entry. A backup's own backups are not followed.
func (p Process) RosterWithBackups(roster []string) (entries []string, backupOf map[string]string) {
	backupOf = map[string]string{}
	for _, agent := range roster {
		if slices.Contains(entries, agent) {
			continue
		}
		entries = append(entries, agent)
		for _, b := range p.Agents[agent].Backup {
			if slices.Contains(entries, b) || slices.Contains(roster, b) {
				continue // a declared entry takes its own place
			}
			entries = append(entries, b)
			backupOf[b] = agent
		}
	}
	return entries, backupOf
}

// LostReviewer reports why a performer of family would leave the item no
// reviewer of another family (SPEC 22.3 decision 4), "" when it would not:
// for an item at station from of flow whose performers so far are of
// families, each judge or approval roster still ahead (from from, the
// station itself included) that keeps a declared entry (or a backup in
// place) of a family outside families must keep one with family added.
func (p Process) LostReviewer(flow Flow, from string, families map[string]bool, family string) string {
	if family == "" || families[family] {
		return "" // no new family: nothing changes for any reviewer
	}
	with := map[string]bool{family: true}
	for f := range families {
		with[f] = true
	}
	ahead := reachableFrom(flow, from)
	for _, name := range stationNames(flow.Stations) {
		if !ahead[name] {
			continue
		}
		st := flow.Stations[name]
		for _, gName := range st.Gates {
			g := p.Gates[gName]
			if g.Kind != "judge" && g.Kind != "approval" {
				continue
			}
			g, roster := p.ReviewRoster(st, g)
			entries, _ := p.RosterWithBackups(roster)
			if p.otherFamily(entries, families) && !p.otherFamily(entries, with) {
				return fmt.Sprintf("would leave no reviewer of another family (gate %s at station %s, roster %q holds only family %s)",
					gName, name, g.Roster, family)
			}
		}
	}
	return ""
}

// otherFamily reports whether any of agents is of a declared family
// outside families.
func (p Process) otherFamily(agents []string, families map[string]bool) bool {
	for _, a := range agents {
		if f := p.Agents[a].Family; f != "" && !families[f] {
			return true
		}
	}
	return false
}

// reachableFrom is every station reachable from start (start included)
// by next and return.
func reachableFrom(flow Flow, start string) map[string]bool {
	reachable := map[string]bool{}
	if _, ok := flow.Stations[start]; !ok {
		return reachable
	}
	queue := []string{start}
	reachable[start] = true
	for len(queue) > 0 {
		st := flow.Stations[queue[0]]
		queue = queue[1:]
		for _, target := range []string{st.Next, st.Failure} {
			if _, ok := flow.Stations[target]; ok && !reachable[target] {
				reachable[target] = true
				queue = append(queue, target)
			}
		}
	}
	return reachable
}

// diagnoseBackups checks each agent's backup list and spend: a backup must
// be another declared agent, named once; spend is "paid" or unset.
func (p Process) diagnoseBackups() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Agents) {
		a := p.Agents[name]
		for i, b := range a.Backup {
			loc := fmt.Sprintf("agents.%s.backup[%d]", name, i)
			_, declared := p.Agents[b]
			switch {
			case b == name:
				out = append(out, diagnostic(agentFile, loc, fmt.Sprintf("agent %q names itself as its backup", name),
					"a cooling agent cannot stand in for itself", "name another agent of the pool, or remove the entry"))
			case !declared:
				out = append(out, diagnostic(agentFile, loc, fmt.Sprintf("agent %q names backup %q, which agents.toml does not declare", name, b),
					"the driver cannot launch the backup when the agent cools", fmt.Sprintf("declare [agents.%s] or remove it from the backup list", b)))
			case slices.Index(a.Backup, b) < i:
				out = append(out, diagnostic(agentFile, loc, fmt.Sprintf("agent %q names backup %q twice", name, b),
					"the order of its backups is ambiguous", "name each backup once"))
			}
		}
		if len(a.Probe) > 0 && strings.TrimSpace(a.Probe[0]) == "" {
			out = append(out, diagnostic(agentFile, "agents."+name+".probe", fmt.Sprintf("agent %q: probe names no program", name),
				"the driver cannot test whether the agent's service is back", "name the probe's program first, such as probe = [\"agy\", \"-p\", \"Answer ok.\"], or omit probe"))
		}
		if a.Spend != "" && a.Spend != SpendPaid {
			out = append(out, diagnostic(agentFile, "agents."+name+".spend", fmt.Sprintf("agent %q: unknown spend %q", name, a.Spend),
				"status and tui cannot tell whether its use is paid", "use spend = \"paid\", or omit it"))
		}
	}
	return out
}
