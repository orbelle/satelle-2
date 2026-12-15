package kernel

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	repoFile    = ".satelle/satelle.toml"
	agentFile   = ".satelle/agents.toml"
	gateFile    = ".satelle/gates.toml"
	requestFile = ".satelle/requests.toml"
)

func names[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

func diagnoseMode(file, loc string, m Mode) Diagnostics {
	if m == "" || m == Observe || m == Enforce {
		return nil
	}
	return Diagnostics{diagnostic(file, loc, fmt.Sprintf("unknown mode %q", m), "the enforcement posture is ambiguous", "use observe or enforce")}
}

func (p Process) declarations() Diagnostics {
	out := diagnoseMode(repoFile, "mode", p.Mode)
	if strings.TrimSpace(p.Name) == "" {
		out = append(out, diagnostic(repoFile, "name", "factory name is empty", "the policy cannot identify its factory", "set name to the factory name"))
	}
	for _, h := range names(p.Hooks) {
		out = append(out, diagnoseMode(repoFile, "hooks."+h+".mode", p.Hooks[h].Mode)...)
	}
	for _, name := range names(p.Members) {
		m := p.Members[name]
		if m.DefaultWorkflow == "" {
			continue
		}
		f, ok := p.Workflows[m.DefaultWorkflow]
		if !ok {
			out = append(out, diagnostic(repoFile, "members."+name+".default_workflow", fmt.Sprintf("undeclared workflow %q", m.DefaultWorkflow), "new items have no workflow", "choose a declared workflow"))
			continue
		}
		for _, cmd := range p.MissingCommands(name, f) {
			out = append(out, diagnostic(repoFile, "members."+name+".commands", fmt.Sprintf("workflow %q requires undeclared command %q", f.Name, cmd), "this member cannot run its default workflow", "declare the command on this member"))
		}
	}
	for _, name := range names(p.Agents) {
		a := p.Agents[name]
		if a.Family == "" || a.Harness == "" || len(a.Launch) == 0 || a.Launch[0] == "" || a.MaxParallel < 0 {
			out = append(out, diagnostic(agentFile, "agents."+name, "incomplete agent declaration", "dispatch or family checks cannot run", "declare harness, family, launch argv and a non-negative max_parallel"))
		}
	}
	for _, name := range names(p.Rosters) {
		for i, agent := range p.Rosters[name] {
			if _, ok := p.Agents[agent]; !ok {
				out = append(out, diagnostic(agentFile, fmt.Sprintf("rosters.%s[%d]", name, i), fmt.Sprintf("undeclared agent %q", agent), "the roster cannot launch this agent", "declare the agent or remove it from the roster"))
			}
		}
	}
	for _, name := range names(p.Gates) {
		out = append(out, p.diagnoseGate("gates."+name, p.Gates[name])...)
	}
	if len(p.Policies) == 0 {
		out = append(out, warning(requestFile, "policies", "no-andon: no request policy", "agents cannot ask for a decision and may guess", "declare a request policy in requests.toml"))
	}
	for _, name := range names(p.Policies) {
		r := p.Policies[name]
		if !slices.Contains([]string{"delegated", "decision", "approval", "person"}, r.Mode) || r.Role == "" || r.Version < 1 {
			out = append(out, diagnostic(requestFile, "policies."+name, "invalid request policy", "requests cannot be routed", "set mode, role and a positive version"))
		}
	}
	if s := p.Screening; s.Roster != "" {
		if len(p.Rosters[s.Roster]) == 0 {
			out = append(out, diagnostic(requestFile, "screening.roster", "unknown or empty screener roster", "requests cannot be screened", "declare a non-empty roster in agents.toml"))
		}
		if s.Rounds <= 0 {
			out = append(out, diagnostic(requestFile, "screening.rounds", "screening needs positive rounds", "requests may return indefinitely", "set screening.rounds to a positive limit"))
		}
	}
	return out
}

// MissingCommands lists the named commands workflow f needs (station
// commands, station action commands and gate commands) that member does not
// declare: an item of that member cannot run on f.
func (p Process) MissingCommands(member string, f Flow) []string {
	var missing []string
	for _, cmd := range p.workflowCommands(f) {
		if strings.TrimSpace(p.Members[member].Commands[cmd]) == "" {
			missing = append(missing, cmd)
		}
	}
	return missing
}

func (p Process) workflowCommands(f Flow) []string {
	commands := map[string]bool{}
	for _, st := range f.Stations {
		commands[st.Command] = true
		for _, cmd := range st.Commands {
			commands[cmd] = true
		}
		for _, gate := range st.Gates {
			commands[p.Gates[gate].Command] = true
		}
	}
	delete(commands, "")
	return names(commands)
}

// Eligible names the members whose stories can be placed on workflow f
// (appendix A.2): a member whose default_workflow is of f's kind runs that
// default only; any other member runs f when it is the only workflow of its
// kind. Explicit per-story placement (workflow = "...") is decided per story and
// is not known here.
func (p Process) Eligible(f Flow) []string {
	sole := true
	for name, other := range p.Workflows {
		if name != f.Name && other.Kind == f.Kind {
			sole = false
		}
	}
	var out []string
	for _, name := range names(p.Members) {
		d := p.Members[name].DefaultWorkflow
		if def, ok := p.Workflows[d]; d != "" && ok && def.Kind == f.Kind {
			if d == f.Name {
				out = append(out, name)
			}
		} else if sole {
			out = append(out, name)
		}
	}
	return out
}

// stationCommand is command for a station's own command: besides being declared
// by some member, a member that can run workflow f must declare it, or install
// cannot derive its permission.
func (p Process) stationCommand(file, loc, command string, f Flow) Diagnostics {
	if ds := p.command(file, loc, command); len(ds) != 0 {
		return ds
	}
	eligible := p.Eligible(f)
	for _, name := range eligible {
		if strings.TrimSpace(p.Members[name].Commands[command]) != "" {
			return nil
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	return Diagnostics{diagnostic(file, loc, fmt.Sprintf("command %q is declared by no member that can run workflow %q (%s)", command, f.Name, strings.Join(eligible, ", ")),
		"satelle install --harness claude cannot derive its permission and fails after apply", "declare the command under members.<name>.commands of a member whose stories run this workflow")}
}

func (p Process) command(file, loc, command string) Diagnostics {
	for _, member := range p.Members {
		if strings.TrimSpace(member.Commands[command]) != "" {
			return nil
		}
	}
	return Diagnostics{diagnostic(file, loc, fmt.Sprintf("undeclared command %q", command), "the driver cannot run this command", "declare the named command under members.<name>.commands in satelle.toml")}
}

func (p Process) diagnoseGate(loc string, g Gate) Diagnostics {
	out := diagnoseMode(gateFile, loc+".mode", g.Mode)
	if g.Timeout != "" {
		if d, err := time.ParseDuration(g.Timeout); err != nil || d <= 0 {
			out = append(out, diagnostic(gateFile, loc+".timeout", "invalid timeout", "the gate cannot bound its run", "use a positive duration such as 15m"))
		}
	}
	if g.Command != "" {
		out = append(out, p.command(gateFile, loc+".command", g.Command)...)
	}
	if g.Kind != "check" && (g.Command != "" || g.Builtin != "") || g.Builtin != "fields" && len(g.Fields) != 0 {
		out = append(out, diagnostic(gateFile, loc, "check fields conflict with the gate kind or builtin", "part of the declared obligation would be ignored", "use command or builtin only on checks, and fields only on the fields builtin"))
	}
	switch g.Kind {
	case "check":
		if (g.Command == "") == (g.Builtin == "") {
			out = append(out, diagnostic(gateFile, loc, "check needs exactly one command or builtin", "the check has no unambiguous implementation", "name one declared command or one builtin"))
		}
		switch g.Builtin {
		case "fields":
			if len(g.Fields) == 0 {
				out = append(out, diagnostic(gateFile, loc+".fields", "empty fields check", "the check would always pass", "declare field predicates"))
			}
			out = append(out, diagnoseChecks(gateFile, loc+".fields", g.Fields)...)
		case "", "scope", "policy-validate", "migration-preview", "weakening", "coverage":
		default:
			out = append(out, diagnostic(gateFile, loc+".builtin", fmt.Sprintf("unknown builtin %q", g.Builtin), "the check cannot run", "choose a supported builtin or name a command"))
		}
	case "judge":
		if g.Skill == "" || len(p.Rosters[g.Roster]) == 0 || g.Panel < 0 {
			out = append(out, diagnostic(gateFile, loc, "judge needs a skill, a non-empty roster and a valid panel size", "no judge panel can run", "name a skill and a declared roster and use a positive panel size"))
		}
	case "approval", "word":
		if g.Role == "" {
			out = append(out, diagnostic(gateFile, loc+".role", "gate has no role", "no principal can satisfy the gate", "name the required role"))
		}
	default:
		out = append(out, diagnostic(gateFile, loc+".kind", fmt.Sprintf("unknown gate kind %q", g.Kind), "the gate cannot run", "use check, judge, approval or word"))
	}
	return out
}
