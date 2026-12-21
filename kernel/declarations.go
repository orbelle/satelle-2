package kernel

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	repoFile    = ".satelle/satelle.toml"
	agentFile   = ".satelle/agents.toml"
	gateFile    = ".satelle/gates.toml"
	requestFile = ".satelle/requests.toml"
)

func names[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

// ParseWindow reads a jidoka window: a positive count and a unit d, h or m
// (14d is fourteen days). An empty window is unset.
func ParseWindow(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	if len(s) < 2 {
		return 0, fmt.Errorf("invalid window %q", s)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid window %q", s)
	}
	switch unit := s[len(s)-1]; unit {
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'm':
		return time.Duration(n) * time.Minute, nil
	default:
		return 0, fmt.Errorf("invalid window %q", s)
	}
}

// DeclaresVerdictFile also covers embedded placeholders such as --out={verdict}.
// Check at dispatch too: an older applied policy may predate this restriction.
func DeclaresVerdictFile(argv []string) bool {
	return slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, "{verdict}") })
}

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
		if p.Hooks[h].ContextLimitBytes < 0 {
			out = append(out, diagnostic(repoFile, "hooks."+h+".context_limit_bytes", "context limit must not be negative",
				"the hook cannot tell whether the constitution fits its session-start context", "set a positive byte count measured for the harness, or leave it unset for no limit"))
		}
	}
	if m := p.BreakGlassMax(); m != "" {
		if d, err := time.ParseDuration(m); err != nil || d <= 0 {
			out = append(out, diagnostic(repoFile, "breakglass.max_duration", fmt.Sprintf("breakglass.max_duration must be a positive Go duration, not %q", m),
				"the longest break-glass a person may open is ambiguous", "set max_duration to a positive Go duration, or remove the key for no maximum"))
		}
	}
	if p.Jidoka.Repeat < 0 || p.Jidoka.Refusals < 0 {
		out = append(out, diagnostic(repoFile, "jidoka", "jidoka limits must not be negative", "repeat faults cannot be counted", "set repeat and refusals to zero or a positive count"))
	}
	if p.Flow != nil && p.Flow.OpenLimit != nil && *p.Flow.OpenLimit <= 0 {
		out = append(out, diagnostic(repoFile, "flow.open_limit", fmt.Sprintf("flow.open_limit must be a positive integer, not %d", *p.Flow.OpenLimit),
			"the limit on open work is ambiguous", "set open_limit to a positive count of open stories, or remove the key for no limit"))
	}
	if p.Flow != nil && p.Flow.OpenDays != nil {
		switch {
		case *p.Flow.OpenDays <= 0:
			out = append(out, diagnostic(repoFile, "flow.open_days", fmt.Sprintf("flow.open_days must be a positive integer, not %d", *p.Flow.OpenDays),
				"the limit on open work cannot follow the factory's throughput", "set open_days to a positive count of days of throughput, or remove the key"))
		case p.Flow.OpenLimit == nil:
			out = append(out, diagnostic(repoFile, "flow.open_days", "flow.open_days needs flow.open_limit, the limit in force when the factory has finished nothing",
				"with nothing done in the last 7 days the limit would be zero", "set open_limit to a positive count of open stories, or remove open_days"))
		}
	}
	if p.Flow != nil {
		for _, role := range p.Flow.OverLimitRoles {
			if strings.TrimSpace(role) == "" {
				out = append(out, diagnostic(repoFile, "flow.over_limit_roles", "flow.over_limit_roles names an empty role",
					"nobody could be named to confirm a story raised over the open limit", "name roles such as owner and operator, or remove the key for those two"))
			}
		}
	}
	out = append(out, p.diagnoseFlow()...)
	out = append(out, p.diagnoseKaizen()...)
	out = append(out, p.diagnoseOwnedTwice()...)
	if _, err := ParseWindow(p.Jidoka.Window); err != nil {
		out = append(out, diagnostic(repoFile, "jidoka.window", err.Error(), "repeat faults have no window", "use a positive duration such as 14d"))
	}
	for _, name := range names(p.Members) {
		out = append(out, p.diagnoseRoutes(name)...)
		m := p.Members[name]
		out = append(out, diagnoseMemberChecks(name, m)...)
		out = append(out, diagnoseMemberNeeds(name, m)...)
		out = append(out, diagnoseMemberOwns(name, m)...)
		out = append(out, diagnoseMemberEnv(name, m)...)
		out = append(out, diagnoseMemberServices(name, m)...)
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
	switch p.Judges.Session {
	case "", "cold":
	case "long":
		out = append(out, warning(agentFile, "judges.session", "long-reviewer: persistent reviewers weaken independence", "this runner always starts cold", "use session = \"cold\""))
	default:
		out = append(out, diagnostic(agentFile, "judges.session", "unknown judge session mode", "review isolation is ambiguous", "use cold"))
	}
	for _, name := range names(p.Agents) {
		a := p.Agents[name]
		if a.Family == "" || a.Harness == "" || len(a.Launch) == 0 || a.Launch[0] == "" || a.MaxParallel < 0 {
			out = append(out, diagnostic(agentFile, "agents."+name, "incomplete agent declaration", "dispatch or family checks cannot run", "declare harness, family, launch argv and a non-negative max_parallel"))
		}
		if DeclaresVerdictFile(a.Launch) {
			out = append(out, diagnostic(agentFile, "agents."+name+".launch", "unsupported {verdict} placeholder", "reviewed code can overwrite a verdict file", "remove {verdict} and return the verdict on stdout"))
		}
	}
	out = append(out, p.diagnosePool()...)
	out = append(out, p.diagnoseHeadlessPermissions()...)
	out = append(out, p.diagnoseByteLimits()...)
	out = append(out, p.diagnoseRiskRules()...)
	out = append(out, p.diagnoseUnavailable()...)
	out = append(out, p.diagnoseBackups()...)
	out = append(out, p.Driver.diagnoseGitIdentity()...)
	out = append(out, p.Driver.diagnoseApplyWait()...)
	out = append(out, p.Driver.diagnoseCheckCaches()...)
	out = append(out, p.diagnoseDriverReload()...)
	out = append(out, p.OrchestratorDiagnostics()...)
	out = append(out, p.DiagnosePrincipals()...)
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
	out = append(out, p.diagnoseNeeds()...)
	out = append(out, p.diagnoseCapacities()...)
	out = append(out, p.diagnoseGateHosts()...)
	out = append(out, p.diagnoseAdmission()...)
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

// diagnoseRoutes checks a member's category routing
// ([members.<m>.workflows]): each category must be one the story kind's shape
// allows (when it lists any) and route to a declared workflow of kind story
// whose commands the member declares.
func (p Process) diagnoseRoutes(member string) Diagnostics {
	var out Diagnostics
	routes := p.Members[member].Workflows
	allowed := p.Shapes["story"].Categories
	for _, category := range names(routes) {
		loc := "members." + member + ".workflows." + category
		workflow := routes[category]
		if !ValidLabel(category) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("category %q must be a plain name", category), "no story can carry this category", "use a plain name such as feature or docs"))
			continue
		}
		if len(allowed) > 0 && !slices.Contains(allowed, category) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("category %q is not declared in kinds/story.toml (categories: %s)", category, strings.Join(allowed, ", ")),
				"no well-shaped story is routed by this entry", "route a declared category or add it to kinds/story.toml categories"))
		}
		f, ok := p.Workflows[workflow]
		switch {
		case !ok:
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("undeclared workflow %q", workflow), "stories of this category have no workflow", "route the category to a declared workflow"))
			continue
		case f.Kind != "story":
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("workflow %q carries kind %q, not story", workflow, f.Kind), "stories cannot be placed on it", "route the category to a workflow of kind story"))
			continue
		}
		for _, cmd := range p.MissingCommands(member, f) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("workflow %q requires undeclared command %q", workflow, cmd), "this member cannot run the workflow its category routes to", "declare the command on this member"))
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
			commands[p.Gates[gate].Rerun] = true
		}
	}
	delete(commands, "")
	return names(commands)
}

// Runners names the members that can run workflow f: those declaring every
// command it needs (MissingCommands). Placement (appendix A.2, SPEC 13) is by
// the story's own workflow, the member's default or the sole workflow of the
// kind, so any member that can run f can be given it; whether one is, is decided
// per story. Validation (a workflow needs a runner) and install (permissions
// from every runner's templates) share this one rule.
func (p Process) Runners(f Flow) []string {
	var out []string
	for _, name := range names(p.Members) {
		if len(p.MissingCommands(name, f)) == 0 {
			out = append(out, name)
		}
	}
	return out
}

// diagnoseRunners reports a workflow that no member can run in full, naming
// what each member lacks; install could not derive its permissions.
func (p Process) diagnoseRunners(file string, f Flow) Diagnostics {
	if len(p.workflowCommands(f)) == 0 || len(p.Runners(f)) != 0 || len(p.Members) == 0 {
		return nil
	}
	var lacks []string
	for _, name := range names(p.Members) {
		lacks = append(lacks, fmt.Sprintf("%s lacks %s", name, strings.Join(p.MissingCommands(name, f), ", ")))
	}
	return Diagnostics{diagnostic(file, "stations", fmt.Sprintf("no member declares every command workflow %q needs (%s)", f.Name, strings.Join(lacks, "; ")),
		"no story can run it and satelle install --harness claude cannot derive its permissions", "declare all of its commands under one member's commands in satelle.toml")}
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
	if g.Rerun != "" {
		if g.Kind != "check" || g.Command == "" {
			out = append(out, diagnostic(gateFile, loc+".rerun", "rerun on a gate that runs no command", "only a command check's failed tests can be run again", "remove rerun, or set it only on a command check"))
		} else {
			out = append(out, p.command(gateFile, loc+".rerun", g.Rerun)...)
		}
	}
	if g.Report != "" && (g.Report != ReportWhole || g.Kind != "check" || g.Command == "") {
		out = append(out, diagnostic(gateFile, loc+".report", fmt.Sprintf("report %q on a gate that is not a command check, or not whole", g.Report),
			"no review prompt can carry the check's whole report", "set report = \"whole\" only on a command check, or remove it"))
	}
	if g.Resource != "" {
		switch {
		case g.Kind != "check" || g.Builtin != "":
			out = append(out, diagnostic(gateFile, loc+".resource", "resource on a gate that takes no slot", "builtin checks, judges, approvals and words never queue on a check slot", "remove resource, or set it only on a command check"))
		case !ValidResource(g.Resource):
			out = append(out, diagnostic(gateFile, loc+".resource", fmt.Sprintf("invalid resource %q", g.Resource), "the check cannot name its host slot", "use a non-blank name without path separators, such as go-test"))
		}
	}
	if g.Capacity != nil {
		switch {
		case g.Kind != "check" || g.Builtin != "" || g.Command == "":
			out = append(out, diagnostic(gateFile, loc+".capacity", "capacity on a gate that takes no slot", "only command checks queue on a check slot, so the capacity would admit nothing", "remove capacity, or set it on a command check that names a resource"))
		case g.Resource == "":
			out = append(out, diagnostic(gateFile, loc+".capacity", "capacity without a resource", "the default host check slot admits one run, so the capacity would be ignored", "name the slot with resource = \"NAME\" beside capacity, such as resource = \"go-test\""))
		case *g.Capacity < 1 || *g.Capacity > MaxCapacity:
			out = append(out, diagnostic(gateFile, loc+".capacity", fmt.Sprintf("capacity %d is out of range", *g.Capacity), "the resource cannot size its host slots", fmt.Sprintf("use a capacity from 1 to %d", MaxCapacity)))
		}
	}
	if g.Kind != "check" && (g.Command != "" || g.Builtin != "") || g.Builtin != "fields" && (len(g.Fields) != 0 || g.Shape) {
		out = append(out, diagnostic(gateFile, loc, "check fields conflict with the gate kind or builtin", "part of the declared obligation would be ignored", "use command or builtin only on checks, and fields only on the fields builtin"))
	}
	if g.Kind == "judge" || g.Kind == "approval" || g.Kind == AssessKind {
		if g.Combine != "" && g.Combine != "all" || g.Panel < 0 {
			out = append(out, diagnostic(gateFile, loc, "unsupported review panel", "the verdict cannot be combined", "use a positive panel size and combine = \"all\""))
		}
		if g.Kind == "approval" && g.Roster != "" && len(p.Rosters[g.Roster]) == 0 {
			out = append(out, diagnostic(gateFile, loc, "unknown or empty approval roster", "no reviewer can approve", "declare the roster in agents.toml"))
		}
	}
	switch g.Kind {
	case "check":
		if (g.Command == "") == (g.Builtin == "") {
			out = append(out, diagnostic(gateFile, loc, "check needs exactly one command or builtin", "the check has no unambiguous implementation", "name one declared command or one builtin"))
		}
		switch g.Builtin {
		case "fields":
			if len(g.Fields) == 0 && !g.Shape {
				out = append(out, diagnostic(gateFile, loc+".fields", "empty fields check", "the check would always pass", "declare field predicates, or shape = true to check the item kind's shape (kinds/)"))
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
	case AssessKind:
		if g.Skill == "" || len(p.Rosters[g.Roster]) == 0 || g.Panel > 1 {
			out = append(out, diagnostic(gateFile, loc, "assess gate needs a skill, a non-empty roster and a panel of one", "no cold judge can assess a story", "name a skill and a declared roster, and leave panel at 1"))
		}
	case "approval", "word":
		if g.Role == "" {
			out = append(out, diagnostic(gateFile, loc+".role", "gate has no role", "no principal can satisfy the gate", "name the required role"))
		}
	default:
		out = append(out, diagnostic(gateFile, loc+".kind", fmt.Sprintf("unknown gate kind %q", g.Kind), "the gate cannot run", "use check, judge, assess, approval or word"))
	}
	return out
}

// diagnoseCapacities reports gates that name one resource with different
// capacities (none declared counts as one): the resource's slots would be
// sized by whichever gate ran first.
func (p Process) diagnoseCapacities() Diagnostics {
	first := map[string]string{}
	var out Diagnostics
	for _, name := range names(p.Gates) {
		g := p.Gates[name]
		if g.Resource == "" || g.Kind != "check" || g.Builtin != "" {
			continue
		}
		other, ok := first[g.Resource]
		if !ok {
			first[g.Resource] = name
			continue
		}
		if o := p.Gates[other]; o.Slots() != g.Slots() {
			out = append(out, diagnostic(gateFile, "gates."+name+".capacity",
				fmt.Sprintf("gates %s and %s name resource %q with different capacities (%d and %d)", other, name, g.Resource, o.Slots(), g.Slots()),
				"the resource's slots would be sized by whichever gate ran first", "declare the same capacity on every gate that names the resource"))
		}
	}
	return out
}

// ValidResource reports whether name can name a check resource slot: not
// blank, no surrounding whitespace, no path separators, no control characters.
func ValidResource(name string) bool {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool { return r == '/' || r == '\\' || r < 0x20 || r == 0x7f })
}

// diagnoseGitIdentity checks [driver] git_name and git_email: both or
// neither, each a value Git accepts as an identity.
func (d Driver) diagnoseGitIdentity() Diagnostics {
	if d.GitName == "" && d.GitEmail == "" {
		return nil
	}
	const consequence = "the driver cannot author its commits as the declared identity"
	const suggestion = "set both git_name and git_email under [driver] (for example git_name = \"Satelle\", git_email = \"satelle@example.com\"), or neither for the default Satelle <satelle@localhost>"
	var out Diagnostics
	if d.GitName == "" || d.GitEmail == "" {
		out = append(out, diagnostic(repoFile, "driver", "git_name and git_email must be set together", consequence, suggestion))
	}
	if d.GitName != "" && !gitIdentityPart(d.GitName) {
		out = append(out, diagnostic(repoFile, "driver.git_name", fmt.Sprintf("malformed git_name %q", d.GitName), consequence, suggestion))
	}
	if d.GitEmail != "" {
		local, domain, ok := strings.Cut(d.GitEmail, "@")
		if !gitIdentityPart(d.GitEmail) || strings.ContainsAny(d.GitEmail, " \t") || !ok || local == "" || domain == "" {
			out = append(out, diagnostic(repoFile, "driver.git_email", fmt.Sprintf("malformed git_email %q", d.GitEmail), consequence, suggestion))
		}
	}
	return out
}

// diagnoseDriverReload checks [driver] reload, restart and member: reload
// lists only the triggers binary and policy, each once; restart is a plain
// one-line value; member, when set, is a declared member.
func (p Process) diagnoseDriverReload() Diagnostics {
	d := p.Driver
	var out Diagnostics
	seen := map[string]bool{}
	for i, trigger := range d.Reload {
		loc := fmt.Sprintf("driver.reload[%d]", i)
		switch {
		case trigger != ReloadBinary && trigger != ReloadPolicy:
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("unknown reload trigger %q", trigger),
				"satelle serve cannot tell when to re-execute itself",
				"list binary (its executable changed) and/or policy (the applied [driver] restart changed), or set reload = [] to turn re-execution off (unset reload means [\"binary\", \"policy\"])"))
		case seen[trigger]:
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("reload trigger %q is listed twice", trigger),
				"the declaration is ambiguous", "list each trigger once"))
		}
		seen[trigger] = true
	}
	if d.Restart != "" && !gitIdentityPart(d.Restart) {
		out = append(out, diagnostic(repoFile, "driver.restart", fmt.Sprintf("malformed restart %q", d.Restart),
			"a running satelle serve cannot compare it", "use a plain one-line value, such as a date or a counter"))
	}
	if d.Restart != "" && !d.ReloadsOn(ReloadPolicy) {
		out = append(out, warning(repoFile, "driver.restart", "restart is set but reload does not list policy",
			"changing restart never re-executes satelle serve", "add \"policy\" to [driver] reload, or remove restart"))
	}
	if d.Health != "" {
		if h, err := time.ParseDuration(d.Health); err != nil || h <= 0 {
			out = append(out, diagnostic(repoFile, "driver.health", fmt.Sprintf("health %q is not a positive duration", d.Health),
				"a reloaded satelle serve has no health window to prove itself in",
				"use a Go duration such as 2m or 90s, or leave health unset for the default "+DefaultHealth.String()))
		}
	}
	if d.Member != "" {
		if _, ok := p.Members[d.Member]; !ok {
			out = append(out, diagnostic(repoFile, "driver.member", fmt.Sprintf("undeclared member %q", d.Member),
				"satelle status cannot compare the driver's build with that member's main", "name a member declared under [members]"))
		}
	}
	return out
}

// gitIdentityPart reports whether s is a non-blank name or email Git can
// write into an author line: no angle brackets, no control characters.
func gitIdentityPart(s string) bool {
	if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "<>") {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func (p Process) diagnoseNeeds() Diagnostics {
	var out Diagnostics
	for _, gate := range names(p.Needs) {
		loc := "needs." + gate
		if _, ok := p.Gates[gate]; !ok {
			out = append(out, diagnostic(gateFile, loc, fmt.Sprintf("needs names undeclared gate %q", gate),
				"no host check can say which gate the programs serve", "declare the gate in [gates] or correct its name in [needs]"))
		}
		if len(p.Needs[gate]) == 0 {
			out = append(out, diagnostic(gateFile, loc, "empty needs list", "the declaration names no program to check", "list the programs the gate calls, or remove the entry"))
		}
		for i, program := range p.Needs[gate] {
			if strings.TrimSpace(program) == "" || strings.ContainsFunc(program, unicode.IsSpace) {
				out = append(out, diagnostic(gateFile, fmt.Sprintf("%s[%d]", loc, i), fmt.Sprintf("invalid program %q", program),
					"a host cannot look the program up on its PATH", "name one program, such as shellcheck, or its absolute path"))
			}
		}
	}
	return out
}

func (p Process) ProgramsNeeded() map[string][]string {
	out := map[string][]string{}
	for _, gate := range names(p.Needs) {
		for _, program := range p.Needs[gate] {
			if !slices.Contains(out[program], gate) {
				out[program] = append(out[program], gate)
			}
		}
	}
	return out
}

var programName = regexp.MustCompile(`^(/[^\s/][^\s]*|[A-Za-z0-9_][A-Za-z0-9._+-]*)$`)

func ProgramName(s string) bool { return programName.MatchString(s) }

func diagnoseMemberNeeds(name string, m Member) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for i, program := range m.Needs {
		if !ProgramName(program) || seen[program] {
			out = append(out, diagnostic(repoFile, fmt.Sprintf("members.%s.needs[%d]", name, i), fmt.Sprintf("need %q is not a program name, or is repeated", program),
				"no host can look it up on its PATH, so no host can be found to claim this member's stories", "name each program once, such as flyctl, or its absolute path"))
		}
		seen[program] = true
	}
	return out
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func diagnoseMemberEnv(name string, m Member) []Diagnostic {
	var out []Diagnostic
	for _, key := range names(m.Env) {
		loc := "members." + name + ".env." + key
		switch {
		case !envName.MatchString(key):
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("%q is not an environment variable name", key),
				"the member's commands cannot be given it", "name it with letters, digits and underscores, not starting with a digit"))
		case strings.HasPrefix(key, "SATELLE_"), key == "GIT_DIR", key == "GIT_WORK_TREE":
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("%s is set by Satelle, not by a member", key),
				"Satelle sets or removes it for every land and post-land command", "choose another name"))
		case strings.ContainsRune(m.Env[key], 0):
			out = append(out, diagnostic(repoFile, loc, "the value holds a NUL byte", "no process environment can carry it", "remove the NUL byte"))
		}
	}
	return out
}

func (p Process) MemberNeeds() []string {
	var out []string
	for _, name := range names(p.Members) {
		for _, program := range p.Members[name].Needs {
			if !slices.Contains(out, program) {
				out = append(out, program)
			}
		}
	}
	slices.Sort(out)
	return out
}

func diagnoseMemberChecks(name string, m Member) []Diagnostic {
	if len(m.Checks) == 0 {
		return nil
	}
	var out []Diagnostic
	if _, ok := m.GitHubRepo(); !ok {
		out = append(out, diagnostic(repoFile, "members."+name+".checks", fmt.Sprintf("checks need a GitHub origin, not %q", m.Origin),
			"the driver cannot read this member's check runs", "set origin to the member's github.com repository, or remove checks"))
	}
	seen := map[string]bool{}
	for _, w := range m.Checks {
		if strings.TrimSpace(w) == "" || seen[w] {
			out = append(out, diagnostic(repoFile, "members."+name+".checks", fmt.Sprintf("check workflow %q is blank or repeated", w),
				"a check run cannot be matched to one workflow", "name each GitHub Actions workflow once"))
		}
		seen[w] = true
	}
	return out
}
