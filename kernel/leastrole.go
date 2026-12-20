package kernel

import (
	"fmt"
	"slices"
	"strings"
)

const (
	RoleOrchestrator = "orchestrator"
	RoleOwner        = "owner"
	RoleIntake       = "intake"
)

type Guard struct {
	Command, Role string
	Person        bool
}

var Guards = []Guard{
	{Command: "park", Role: RoleOrchestrator, Person: true},
	{Command: "unpark", Role: RoleOrchestrator, Person: true},
	{Command: "resume", Role: RoleOrchestrator},
	{Command: "return", Role: RoleOrchestrator},
	{Command: "land", Role: RoleOrchestrator},
	{Command: "policy apply", Role: RoleOrchestrator},
	{Command: "story new", Role: RoleIntake},
	{Command: "story confirm", Role: RoleOrchestrator},
	{Command: "story cancel", Role: RoleOrchestrator},
	{Command: "candidate abandon", Role: RoleOrchestrator},
	{Command: "update", Role: RoleOrchestrator, Person: true},
	{Command: "story close", Role: RoleOwner},
	{Command: "story done", Role: RoleOwner},
	{Command: "principal add", Role: RoleOwner},
	{Command: "advisory accept", Role: RoleOwner},
	{Command: "policy apply --cancel", Role: RoleOwner},
	{Command: "hub token", Role: RoleOwner},
	{Command: "hub seed", Role: RoleOwner},
	{Command: "hub invite", Role: RoleOwner},
	{Command: "hub members", Role: RoleOwner},
}

func GuardsOf(role string) []Guard {
	var out []Guard
	for _, g := range Guards {
		if g.Role == role {
			out = append(out, g)
		}
	}
	return out
}

func PersonGuard(argv []string) (Guard, bool) {
	if len(argv) > 0 && argv[0] == "satelle" {
		argv = argv[1:]
	}
	for _, g := range GuardsOf(RoleOwner) {
		if guardNames(g, argv) {
			return g, true
		}
	}
	return Guard{}, false
}

func guardNames(g Guard, argv []string) bool {
	var words, flags []string
	for _, w := range strings.Fields(g.Command) {
		if strings.HasPrefix(w, "-") {
			flags = append(flags, w)
		} else {
			words = append(words, w)
		}
	}
	if len(argv) < len(words) || !slices.Equal(argv[:len(words)], words) {
		return false
	}
	for _, f := range flags {
		if !slices.ContainsFunc(argv[len(words):], func(a string) bool { return a == f || strings.HasPrefix(a, f+"=") }) {
			return false
		}
	}
	return true
}

func quoted(cmds []string) string {
	q := make([]string, len(cmds))
	for i, c := range cmds {
		q[i] = "`" + c + "`"
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}

func (p Process) orchestratorLeastRoleEntry() string {
	var cmds []string
	for _, g := range GuardsOf(RoleOrchestrator) {
		cmds = append(cmds, "satelle "+g.Command+" *")
	}
	return "Run the satelle commands whose least role is orchestrator, in the control checkout as the orchestrator principal: " + quoted(cmds) + "."
}

func (p Process) orchestratorPersonEntry() string {
	var cmds []string
	for _, g := range GuardsOf(RoleOwner) {
		cmds = append(cmds, "satelle "+g.Command)
	}
	return "Never run a command whose least role is a person (owner): " + quoted(cmds) + "; when one is needed, name it for the owner to run, with its arguments and why."
}

func (p Process) TrainFlows() []string {
	var out []string
	for _, name := range names(p.Workflows) {
		f := p.Workflows[name]
		if f.Stations[f.Start].Action == "select" {
			out = append(out, name)
		}
	}
	return out
}

func (f Flow) Route() []string {
	var out []string
	seen := map[string]bool{}
	for name := f.Start; name != "" && !seen[name]; name = f.Stations[name].Next {
		if _, ok := f.Stations[name]; !ok {
			break
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func (p Process) ReleaseSteps() []string {
	var out []string
	add := func(cmd string) {
		if !slices.Contains(out, cmd) && NeverListMatch("`"+cmd+"`") == "" {
			out = append(out, cmd)
		}
	}
	for _, name := range p.TrainFlows() {
		f := p.Workflows[name]
		for _, station := range f.Route() {
			st := f.Stations[station]
			switch {
			case st.Action == "land":
				add("satelle land *")
			case st.Action == "run" && st.Command != "":
				for _, member := range names(p.Members) {
					template, ok := p.Members[member].Commands[st.Command]
					if !ok {
						continue
					}
					if pattern, err := CommandPattern(template); err == nil {
						add(pattern)
					}
				}
			}
		}
	}
	return out
}

func (p Process) orchestratorReleaseEntry() string {
	steps := p.ReleaseSteps()
	if len(steps) == 0 {
		return ""
	}
	return fmt.Sprintf("Run the release workflow's steps in route order (%s), until the driver performs them: %s.", strings.Join(p.TrainFlows(), ", "), quoted(steps))
}

func (p Process) UpkeepPrograms() []string {
	var out []string
	for _, h := range p.RequiredHarnesses() {
		if prog := p.HarnessProgram(h); !slices.Contains(out, prog) {
			out = append(out, prog)
		}
	}
	for _, prog := range names(p.ProgramsNeeded()) {
		if !slices.Contains(out, prog) {
			out = append(out, prog)
		}
	}
	return out
}

func (p Process) UpkeepCommands() []string {
	var out []string
	for _, h := range p.RequiredHarnesses() {
		out = append(out, p.HarnessProgram(h)+" --version", p.HarnessProgram(h)+" update")
	}
	for _, prog := range p.UpkeepPrograms() {
		for _, cmd := range []string{prog + " --version", "command -v " + prog} {
			if !slices.Contains(out, cmd) {
				out = append(out, cmd)
			}
		}
	}
	return out
}

func (p Process) orchestratorUpkeepEntry() string {
	cmds := p.UpkeepCommands()
	if len(cmds) == 0 {
		return ""
	}
	return "Keep this host's programs current, those the factory's agents and gates declare: " + quoted(cmds) + "."
}

func JoinedHostCommands(hosts []string, self string) []string {
	var out []string
	for _, h := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		if h == "" || h == self || strings.ContainsAny(h, " */`") {
			continue
		}
		out = append(out, "hc send "+h+"/* *", "hc exec --on "+h+" *")
	}
	return out
}

func SimpleCommand(command string) bool {
	return !commandCompound.MatchString(command) && !strings.ContainsAny(command, "<>\r")
}

func RuleMatches(pattern, command string) bool {
	if globMatch(pattern, command) {
		return true
	}
	bare, ok := strings.CutSuffix(pattern, " *")
	return ok && globMatch(bare, command)
}

func NeverDenies(command string) string {
	for _, deny := range NeverDeny {
		inner, ok := strings.CutPrefix(deny, "Bash(")
		if ok && globMatch(strings.TrimSuffix(inner, ")"), command) {
			return deny
		}
	}
	return ""
}
