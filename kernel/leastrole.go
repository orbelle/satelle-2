package kernel

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

const (
	RoleOrchestrator = "orchestrator"
	RoleOwner        = "owner"
	RoleIntake       = "intake"
)

var roleRank = map[string]int{RoleIntake: 1, RoleOrchestrator: 2, RoleOwner: 3}

type Guard struct {
	Command, Role string
	Person        bool
	With          []string `json:",omitempty"`
}

var Guards = []Guard{
	{Command: "park", Role: RoleOrchestrator, Person: true},
	{Command: "unpark", Role: RoleOrchestrator, Person: true},
	{Command: "resume", Role: RoleOrchestrator},
	{Command: "retry", Role: RoleOrchestrator},
	{Command: "return", Role: RoleOrchestrator},
	{Command: "land", Role: RoleOrchestrator},
	{Command: "policy apply", Role: RoleOrchestrator, With: []string{"SATELLE_ITEM="}},
	{Command: "story new", Role: RoleIntake},
	{Command: "story confirm", Role: RoleOrchestrator},
	{Command: "story cancel", Role: RoleOrchestrator},
	{Command: "candidate abandon", Role: RoleOrchestrator},
	{Command: "candidate close", Role: RoleOrchestrator},
	{Command: "request close", Role: RoleOrchestrator},
	{Command: "story tag", Role: RoleOrchestrator},
	{Command: "priority set", Role: RoleOrchestrator},
	{Command: "priority clear", Role: RoleOrchestrator},
	{Command: "update", Role: RoleOrchestrator, Person: true},
	{Command: "policy apply", Role: RoleOwner},
	{Command: "story close", Role: RoleOwner},
	{Command: "story done", Role: RoleOwner},
	{Command: "story stale", Role: RoleOwner},
	{Command: "story import-1x", Role: RoleOwner},
	{Command: "principal add", Role: RoleOwner},
	{Command: "advisory accept", Role: RoleOwner},
	{Command: "policy apply --cancel", Role: RoleOwner},
	{Command: "hub token", Role: RoleOwner},
	{Command: "hub seed", Role: RoleOwner},
	{Command: "hub invite", Role: RoleOwner},
	{Command: "hub members", Role: RoleOwner},
	{Command: "hub grants", Role: RoleOwner, Person: true},
	{Command: "hub init", Role: RoleOwner},
	{Command: "answer", Role: RoleOwner},
	{Command: "pull --reset", Role: RoleOwner},
	{Command: "serve --recovery", Role: RoleOwner},
}

func GuardedCommands() []string {
	var out []string
	for _, g := range Guards {
		if !slices.Contains(out, g.Command) {
			out = append(out, g.Command)
		}
	}
	return out
}

func (p Process) Guards() []Guard {
	out := make([]Guard, len(Guards))
	for i, g := range Guards {
		g.With = slices.Clone(g.With)
		if role, ok := p.Orchestrator.LeastRoles[g.Command]; ok && roleRank[role] > roleRank[g.Role] {
			g.Role = role
		}
		out[i] = g
	}
	return out
}

func (p Process) GuardsOf(role string) []Guard {
	var out []Guard
	for _, g := range p.Guards() {
		if g.Role == role {
			out = append(out, g)
		}
	}
	return out
}

func GuardsOf(role string) []Guard { return Process{}.GuardsOf(role) }

func (p Process) leastRoleDiagnostics() Diagnostics {
	var out Diagnostics
	known := GuardedCommands()
	for _, cmd := range names(p.Orchestrator.LeastRoles) {
		role := p.Orchestrator.LeastRoles[cmd]
		loc := fmt.Sprintf("orchestrator.least_roles[%q]", cmd)
		if !slices.Contains(known, cmd) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("satelle %s is not a guarded command; guarded commands: %s", cmd, strings.Join(known, ", ")),
				"the least role names no command", "name a guarded command"))
			continue
		}
		if roleRank[role] == 0 {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("least role %q is not intake, orchestrator or owner", role),
				"the command's least role is unchanged", "name intake, orchestrator or owner"))
			continue
		}
		for _, g := range Guards {
			if g.Command == cmd && roleRank[role] < roleRank[g.Role] {
				out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("least role %s is below the kernel's %s for satelle %s", role, g.Role, cmd),
					"the hub still refuses the command below its kernel role, so the allow list would promise what the hub refuses", "raise a least role, never lower one"))
				break
			}
		}
	}
	return out
}

type Invocation struct {
	Env  map[string]string
	Argv []string
}

func ShellWords(command string) ([]string, bool) {
	var out []string
	var w strings.Builder
	inWord, single, double := false, false, false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case single:
			if c == '\'' {
				single = false
			} else {
				w.WriteByte(c)
			}
		case double:
			switch c {
			case '"':
				double = false
			case '$', '`':
				return nil, false
			case '\\':
				if i+1 < len(command) && strings.IndexByte("\"\\$`", command[i+1]) >= 0 {
					i++
				}
				w.WriteByte(command[i])
			default:
				w.WriteByte(c)
			}
		case c == ' ' || c == '\t':
			if inWord {
				out = append(out, w.String())
				w.Reset()
				inWord = false
			}
		case c == '#' && !inWord:
			return nil, false
		case strings.IndexByte(";&|<>()$`*?[]{}~!\n\r\x00", c) >= 0:
			return nil, false
		default:
			inWord = true
			switch c {
			case '\'':
				single = true
			case '"':
				double = true
			case '\\':
				if i+1 >= len(command) || command[i+1] == '\n' {
					return nil, false
				}
				i++
				w.WriteByte(command[i])
			default:
				w.WriteByte(c)
			}
		}
	}
	if single || double {
		return nil, false
	}
	if inWord {
		out = append(out, w.String())
	}
	return out, true
}

func assignment(word string) (string, string, bool) {
	name, value, ok := strings.Cut(word, "=")
	if !ok || name == "" {
		return "", "", false
	}
	for i, r := range name {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9') {
			return "", "", false
		}
	}
	return name, value, true
}

func ParseInvocation(words []string) Invocation {
	inv := Invocation{Env: map[string]string{}}
	for len(words) > 0 {
		name, value, ok := assignment(words[0])
		if !ok {
			break
		}
		inv.Env[name] = value
		words = words[1:]
	}
	inv.Argv = words
	return inv
}

func flagName(word string) (string, string, bool) {
	if !strings.HasPrefix(word, "-") || word == "-" || word == "--" {
		return "", "", false
	}
	name, value, _ := strings.Cut(strings.TrimLeft(word, "-"), "=")
	return name, value, true
}

func hasFlag(args []string, flag string) bool {
	want := strings.TrimLeft(flag, "-")
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, ok := flagName(a)
		return ok && name == want
	})
}

func hasFlagValue(args []string, flag string) bool {
	want := strings.TrimLeft(flag, "-")
	last := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, value, ok := flagName(a)
		if !ok || name != want {
			continue
		}
		switch {
		case strings.Contains(a, "="):
			last = strings.TrimSpace(value)
		case i+1 < len(args) && !strings.HasPrefix(args[i+1], "-"):
			last = strings.TrimSpace(args[i+1])
			i++
		default:
			last = ""
		}
	}
	return last != ""
}

func (g Guard) words() ([]string, []string) {
	var words, flags []string
	for _, w := range strings.Fields(g.Command) {
		if strings.HasPrefix(w, "-") {
			flags = append(flags, w)
		} else {
			words = append(words, w)
		}
	}
	return words, flags
}

func (g Guard) score(inv Invocation) (int, bool) {
	words, flags := g.words()
	argv := inv.Argv
	if len(argv) < len(words) || !slices.Equal(argv[:len(words)], words) {
		return 0, false
	}
	rest := argv[len(words):]
	for _, f := range flags {
		if !hasFlag(rest, f) {
			return 0, false
		}
	}
	score := len(flags)
	if len(g.With) > 0 {
		if !slices.ContainsFunc(g.With, func(w string) bool {
			if name, ok := strings.CutSuffix(w, "="); ok {
				return inv.Env[name] != ""
			}
			return hasFlagValue(rest, w)
		}) {
			return 0, false
		}
		score++
	}
	return score, true
}

func (inv Invocation) Satelle() (Invocation, bool) {
	if len(inv.Argv) == 0 || path.Base(inv.Argv[0]) != "satelle" {
		return inv, false
	}
	inv.Argv = inv.Argv[1:]
	return inv, true
}

func LeastRole(guards []Guard, inv Invocation) (Guard, bool) {
	inv, ok := inv.Satelle()
	if !ok {
		return Guard{}, false
	}
	var best Guard
	bestScore, found := -1, false
	for _, g := range guards {
		s, ok := g.score(inv)
		if !ok {
			continue
		}
		if s > bestScore || s == bestScore && roleRank[g.Role] > roleRank[best.Role] {
			best, bestScore, found = g, s, true
		}
	}
	return best, found
}

func PersonGuard(guards []Guard, inv Invocation) (Guard, bool) {
	g, ok := LeastRole(guards, inv)
	if !ok || g.Role != RoleOwner {
		return Guard{}, false
	}
	return g, true
}

func (p Process) PersonPattern(pattern string) bool {
	_, ok := PersonGuard(p.Guards(), ParseInvocation(strings.Fields(pattern)))
	return ok
}

func (p Process) WithoutPersonPatterns(patterns []string) []string {
	var out []string
	for _, cmd := range patterns {
		if !p.PersonPattern(cmd) {
			out = append(out, cmd)
		}
	}
	return out
}

func (g Guard) Patterns() []string {
	base := "satelle " + g.Command + " *"
	if len(g.With) == 0 {
		return []string{base}
	}
	var out []string
	for _, w := range g.With {
		if name, ok := strings.CutSuffix(w, "="); ok {
			out = append(out, name+"=* "+base)
		} else {
			out = append(out, base+" "+w+" *")
		}
	}
	return out
}

func (p Process) PersonCommands() []string {
	guards := p.Guards()
	var out []string
	for _, g := range guards {
		if g.Role != RoleOwner {
			continue
		}
		cmd := "satelle " + g.Command
		var without []string
		for _, o := range guards {
			if o.Command == g.Command && o.Role != RoleOwner {
				without = append(without, o.With...)
			}
		}
		if len(without) > 0 {
			cmd += " (without " + strings.Join(without, " or ") + ")"
		}
		if !slices.Contains(out, cmd) {
			out = append(out, cmd)
		}
	}
	return out
}

func quoted(cmds []string) string {
	if len(cmds) == 0 {
		return ""
	}
	q := make([]string, len(cmds))
	for i, c := range cmds {
		q[i] = "`" + c + "`"
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}

func (p Process) OrchestratorCommands() []string {
	var cmds []string
	for _, g := range p.GuardsOf(RoleOrchestrator) {
		for _, pattern := range g.Patterns() {
			if !slices.Contains(cmds, pattern) {
				cmds = append(cmds, pattern)
			}
		}
	}
	return cmds
}

func (p Process) orchestratorLeastRoleEntry() string {
	cmds := p.OrchestratorCommands()
	if len(cmds) == 0 {
		return ""
	}
	return "Run the satelle commands whose least role is orchestrator, in the control checkout as the orchestrator principal: " + quoted(cmds) + "."
}

func (p Process) orchestratorPersonEntry() string {
	return "Never run a command whose least role is a person (owner): " + quoted(p.PersonCommands()) + "; when one is needed, name it for the owner to run, with its arguments and why."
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
		if !slices.Contains(out, cmd) && NeverListMatch("`"+cmd+"`") == "" && !p.PersonPattern(cmd) {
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
	for _, prog := range append(names(p.ProgramsNeeded()), p.MemberNeeds()...) {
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
	return "Keep this host's programs current, those the factory's agents, gates and members declare: " + quoted(cmds) + "."
}

func JoinedHosts(hosts []string, self string) []string {
	var out []string
	for _, h := range slices.Compact(slices.Sorted(slices.Values(hosts))) {
		if h != "" && h != self && !strings.ContainsAny(h, " */`'\"\\$") {
			out = append(out, h)
		}
	}
	return out
}

func JoinedHostCommands(hosts []string, self, orchestrator string) []string {
	var out []string
	for _, h := range JoinedHosts(hosts, self) {
		if orchestrator != "" {
			out = append(out, "hc send "+h+"/"+orchestrator+" *")
		}
		out = append(out, "hc exec --on "+h+" *")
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
