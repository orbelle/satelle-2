package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

func (p Process) orchestratorLeastRoleAllow() string {
	var cmds []string
	for _, c := range LeastRole(OrchestratorRole) {
		cmds = append(cmds, "`"+GuardRule(c)+"`")
	}
	return "Run, as the orchestrator principal and outside a lease, every command whose least role is orchestrator: " + strings.Join(cmds, ", ") + "."
}

func (p Process) orchestratorPersonSoftDeny() string {
	var cmds []string
	for _, c := range LeastRole(OwnerRole) {
		cmds = append(cmds, "`satelle "+c+"`")
	}
	return "Never run a command whose least role is a person (" + strings.Join(cmds, ", ") + "); when one is needed, stop and name the exact command for the owner to run at their own terminal, with why."
}

func (p Process) ReleaseWorkflows() []string {
	var out []string
	for _, name := range names(p.Workflows) {
		for _, st := range p.Workflows[name].Stations {
			if st.Action == "land" {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

func (p Process) releaseSteps(flow Flow) []string {
	var steps []string
	seen := map[string]bool{}
	for name := flow.Start; name != "" && !seen[name]; name = flow.Stations[name].Next {
		seen[name] = true
		st, ok := flow.Stations[name]
		if !ok || st.Terminal {
			break
		}
		if st.Command != "" {
			steps = append(steps, st.Command)
		}
		for _, g := range st.Gates {
			if gate, ok := p.Gates[g]; ok && gate.Kind == "check" && gate.Command != "" {
				steps = append(steps, gate.Command)
			}
		}
	}
	return slices.Compact(steps)
}

var placeholder = regexp.MustCompile(`\{[A-Za-z_-]+\}`)

func CommandRule(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, "\n`") {
		return "", false
	}
	return placeholder.ReplaceAllString(text, "*"), true
}

func (p Process) releaseMembers(flow Flow) []string {
	var out []string
	for _, st := range flow.Stations {
		if st.Select.Workflow == "" {
			continue
		}
		for _, m := range names(p.Members) {
			if p.Members[m].Selects(st.Select.Workflow) && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	if len(out) == 0 {
		return names(p.Members)
	}
	slices.Sort(out)
	return out
}

func (p Process) orchestratorReleaseAllow() []string {
	var out []string
	for _, wf := range p.ReleaseWorkflows() {
		var rules []string
		for _, step := range p.releaseSteps(p.Workflows[wf]) {
			for _, m := range p.releaseMembers(p.Workflows[wf]) {
				if rule, ok := CommandRule(p.Members[m].Commands[step]); ok && !slices.Contains(rules, "`"+rule+"`") {
					rules = append(rules, "`"+rule+"`")
				}
			}
		}
		if len(rules) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("Run the steps of release workflow %s by hand, in the member's checkout, when the driver does not: %s.", wf, strings.Join(rules, ", ")))
	}
	return out
}

func (p Process) orchestratorHostsAllow() string {
	return "Reach the joined hosts' orchestrators, each the terminal named orchestrator on its hc machine, and nothing else on those hosts: `hc send */orchestrator *` and `hc exec --on * satelle *`."
}

func (p Process) UpkeepPrograms() []string {
	var out []string
	add := func(program string) {
		if program != "" && program != "satelle" && !slices.Contains(out, program) {
			out = append(out, program)
		}
	}
	for _, h := range p.RequiredHarnesses() {
		add(p.HarnessProgram(h))
	}
	for _, program := range names(p.ProgramsNeeded()) {
		add(program)
	}
	add("hc")
	slices.Sort(out)
	return out
}

func (p Process) orchestratorUpkeepAllow() string {
	var rules []string
	for _, program := range p.UpkeepPrograms() {
		rules = append(rules, "`"+program+" --version`", "`"+program+" update`")
	}
	return "Keep this host's programs that the policy declares current, by their own update command where they have one: " + strings.Join(rules, ", ") + "."
}
