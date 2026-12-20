package kernel

import "fmt"

func (p Process) diagnoseFlow() Diagnostics {
	if p.Flow == nil {
		return nil
	}
	var out Diagnostics
	for _, key := range []struct{ name, value, use string }{
		{"window", p.Flow.Window, "velocity, dwell and complexity have no window"},
		{"stale_age", p.Flow.StaleAge, "no item can be listed stale"},
		{"stale_after", p.Flow.StaleAfter, "no unstarted story can be brought to the owner as stale"},
	} {
		if _, err := ParseWindow(key.value); err != nil {
			out = append(out, diagnostic(repoFile, "flow."+key.name, err.Error(), key.use, "use a positive duration such as 14d, or remove the key"))
		}
	}
	return append(out, p.diagnoseFlowLimits()...)
}

func (p Process) diagnoseFlowLimits() Diagnostics {
	l := p.Flow.Limits
	if l == nil {
		return nil
	}
	var out Diagnostics
	if _, err := ParseWindow(l.LeadTime); err != nil {
		out = append(out, diagnostic(repoFile, "flow.limits.lead_time", err.Error(), "no story's lead time can pass a limit", "use a positive duration such as 1d, or remove the key"))
	}
	for _, station := range names(l.Wait) {
		where := "flow.limits.wait." + station
		if d, err := ParseWindow(l.Wait[station]); err != nil || d <= 0 {
			msg := fmt.Sprintf("%s must be a positive duration, not %q", where, l.Wait[station])
			if err != nil {
				msg = err.Error()
			}
			out = append(out, diagnostic(repoFile, where, msg, "no wait at "+station+" can pass a limit", "use a positive duration such as 2h, or remove the key"))
		}
		out = append(out, p.diagnoseLimitStation(where, station)...)
	}
	for _, station := range names(l.Rounds) {
		where := "flow.limits.rounds." + station
		if l.Rounds[station] <= 0 {
			out = append(out, diagnostic(repoFile, where, fmt.Sprintf("%s must be a positive integer, not %d", where, l.Rounds[station]),
				"no story's rounds at "+station+" can pass a limit", "set how many visits to the station a story may make, or remove the key"))
		}
		out = append(out, p.diagnoseLimitStation(where, station)...)
	}
	return out
}

func (p Process) diagnoseLimitStation(where, station string) Diagnostics {
	if len(p.Workflows) == 0 {
		return nil
	}
	for _, f := range p.Workflows {
		if _, ok := f.Stations[station]; ok {
			return nil
		}
	}
	return Diagnostics{diagnostic(repoFile, where, fmt.Sprintf("no workflow declares station %q", station), "the limit never applies", "name a station a workflow declares, or remove the key")}
}

func (p Process) diagnoseKaizen() Diagnostics {
	k := p.Kaizen
	if k == nil {
		return nil
	}
	var out Diagnostics
	bad := func(key, message, consequence, suggestion string) {
		out = append(out, diagnostic(repoFile, "kaizen."+key, message, consequence, suggestion))
	}
	if k.Repeat != nil && *k.Repeat <= 0 {
		bad("repeat", fmt.Sprintf("kaizen.repeat must be a positive integer, not %d", *k.Repeat),
			"the filter cannot tell a recurring cost from a single one", "set repeat to how many done stories must show a signature, or remove the key")
	}
	if k.Skill == "" {
		if k.Roster != "" || k.Workflow != "" || k.Repeat != nil || k.Member != "" {
			bad("skill", "kaizen declares no skill", "no improvement review runs, so its other keys do nothing", "name the review skill, or remove the [kaizen] table")
		}
		return out
	}
	if k.Roster == "" {
		bad("roster", "kaizen.skill needs a roster", "the review has no agent to run it", "name a roster of agents.toml")
	} else if _, ok := p.Rosters[k.Roster]; !ok {
		bad("roster", fmt.Sprintf("undeclared roster %q", k.Roster), "the review has no agent to run it", "declare the roster in agents.toml or name a declared one")
	}
	if k.Repeat == nil {
		bad("repeat", "kaizen.skill needs repeat", "a proposal can never pass the filter", "set repeat to how many done stories must show a signature (the pack ships 2)")
	}
	switch flow, ok := p.Workflows[k.Workflow]; {
	case k.Workflow == "":
		bad("workflow", "kaizen.skill needs a workflow", "a proposal that passes the filter cannot be raised", "name the workflow improvement stories are placed on")
	case !ok:
		bad("workflow", fmt.Sprintf("undeclared workflow %q", k.Workflow), "a proposal that passes the filter cannot be raised", "name a declared workflow")
	case flow.Kind != "" && flow.Kind != "story":
		bad("workflow", fmt.Sprintf("workflow %q carries %s items, not stories", k.Workflow, flow.Kind), "a proposal that passes the filter cannot be raised", "name a workflow of kind story")
	}
	if _, ok := p.Members[k.Member]; k.Member != "" && !ok {
		bad("member", fmt.Sprintf("undeclared member %q", k.Member), "a proposal that passes the filter cannot be raised", "name a declared member, or remove the key to raise on the reviewed story's member")
	}
	return out
}
