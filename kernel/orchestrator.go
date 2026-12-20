package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const orchestratorRole = "This session is the factory's orchestrator: it raises and routes work, launches and supervises agent sessions and the driver, and never performs a station's work itself."

func (p Process) OrchestratorEnvironment(control string) []string {
	return append([]string{"$defaults", orchestratorRole}, p.OrchestratorFacts(control)...)
}

func (p Process) OrchestratorFacts(control string) []string {
	env := []string{fmt.Sprintf("Factory %q.", p.Name)}
	self := p.Members["self"]
	ctl := "Control repository: the checkout at " + control
	if self.Origin != "" {
		ctl += ", origin " + self.Origin
	}
	env = append(env, ctl+".")
	for _, name := range names(p.Members) {
		if name == "self" {
			continue
		}
		origin := p.Members[name].Origin
		if origin == "" {
			origin = "no origin declared"
		}
		env = append(env, fmt.Sprintf("Member %s: origin %s.", name, origin))
	}
	return env
}

func (p Process) orchestratorOrigins() string {
	var origins []string
	if o := p.Members["self"].Origin; o != "" {
		origins = append(origins, o)
	}
	for _, name := range names(p.Members) {
		if o := p.Members[name].Origin; o != "" && name != "self" {
			origins = append(origins, o)
		}
	}
	if len(origins) == 0 {
		return "the control repository's origin"
	}
	return strings.Join(origins, ", ")
}

func (p Process) orchestratorGeneratedAllow() []string {
	out := []string{
		"Run the satelle commands an operator may run outside a lease, in the control checkout: " + quoted(p.WithoutPersonPatterns([]string{"satelle status", "satelle show *", "satelle story list", "satelle story new *", "satelle sync", "satelle validate", "satelle park *", "satelle unpark *"})) + ".",
		"Manage the driver only through `satelle service status`, `satelle service restart` and `satelle serve --drain`.",
		"Start, read, wait on and stop only the terminals and processes this orchestrator session or satelle serve started, never anyone else's: `hc run *`, `hc read *`, `hc wait *`, `hc kill *` and `hc rm *` of its own child terminals, and the reviewer and worker sessions it launched.",
		"Create branches and push them, never main: `git switch -c *`, `git checkout -b *` and `git push -u origin *` where the branch is not main or master.",
		"Open and merge pull requests on the control repository and the members' origins (" + p.orchestratorOrigins() + "): `gh pr create *`, `gh pr view *` and `gh pr merge *`, never with --admin.",
	}
	for _, e := range []string{p.orchestratorLeastRoleEntry(), p.orchestratorReleaseEntry(), p.orchestratorUpkeepEntry()} {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

func (p Process) orchestratorGeneratedSoftDeny() []string {
	return []string{
		"Never start `satelle serve` in a terminal (hc run or any other); the driver runs as the factory's user service, managed only through `satelle service`.",
		"Never kill or signal satelle serve's own processes (kill, pkill, killall, systemctl kill or a signal to its process group); restart it only with `satelle service restart` or drain it with `satelle serve --drain`.",
		p.orchestratorPersonEntry(),
	}
}

func (p Process) OrchestratorAllow() []string {
	return append(append([]string{"$defaults"}, p.orchestratorGeneratedAllow()...), p.Orchestrator.Allow...)
}

func (p Process) OrchestratorSoftDeny() []string {
	return append(append([]string{"$defaults"}, p.orchestratorGeneratedSoftDeny()...), p.Orchestrator.SoftDeny...)
}

func (p Process) OrchestratorAllowProse() []string {
	return append(p.orchestratorGeneratedAllow(), p.Orchestrator.Allow...)
}

func (p Process) OrchestratorSoftDenyProse() []string {
	return append(p.orchestratorGeneratedSoftDeny(), p.Orchestrator.SoftDeny...)
}

func (p Process) OrchestratorAllowCommands() []string {
	var out []string
	for _, e := range append(p.orchestratorGeneratedAllow(), p.Orchestrator.Allow...) {
		for _, cmd := range ProseCommands(e) {
			if !slices.Contains(out, cmd) {
				out = append(out, cmd)
			}
		}
	}
	return out
}

func (p Process) OrchestratorAllowRules(harness string) []string {
	h, _ := LookupHarness(harness)
	var out []string
	for _, e := range p.orchestratorGeneratedAllow() {
		for _, cmd := range ProseCommands(e) {
			if rule := h.Orchestrator.Syntax.Render("Bash(" + cmd + ")"); !slices.Contains(out, rule) {
				out = append(out, rule)
			}
		}
	}
	return append(out, p.Orchestrator.RulesFor(harness).Allow...)
}

var proseCommand = regexp.MustCompile("`([^`]+)`")

func ProseCommands(entry string) []string {
	var out []string
	for _, m := range proseCommand.FindAllStringSubmatch(entry, -1) {
		out = append(out, m[1])
	}
	return out
}

func NeverListMatch(entry string) string {
	for _, cmd := range ProseCommands(entry) {
		for _, deny := range NeverDeny {
			if DenyMatches(deny, cmd) {
				return deny
			}
		}
	}
	return ""
}

func (p Process) OrchestratorDiagnostics() Diagnostics {
	out := p.leastRoleDiagnostics()
	o := p.Orchestrator
	if o.Harness != "" {
		if _, ok := LookupHarness(o.Harness); !ok {
			out = append(out, diagnostic(repoFile, "orchestrator.harness",
				fmt.Sprintf("harness %q is not registered; registered harnesses: %s", o.Harness, strings.Join(HarnessNames(), ", ")),
				"no orchestrator can be started for it",
				"name a registered harness"))
		}
	}
	prose := 0
	for _, e := range p.orchestratorGeneratedAllow() {
		prose += len(e)
	}
	for _, e := range p.orchestratorGeneratedSoftDeny() {
		prose += len(e)
	}
	over := false
	check := func(key string, entries []string) {
		for i, e := range entries {
			if over {
				return
			}
			loc := fmt.Sprintf("orchestrator.%s[%d]", key, i)
			if strings.TrimSpace(e) == "" {
				out = append(out, diagnostic(repoFile, loc, "empty orchestrator entry", "the classifier is given an empty rule", "remove it or write the rule"))
				continue
			}
			if key == "allow" {
				if deny := NeverListMatch(e); deny != "" {
					out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("orchestrator allow entry names a command on the never-list (%s)", deny), "the orchestrator would be told to do what the never-list forbids", "remove the command from the entry"))
				}
			}
			if prose += len(e); prose > MaxProseByte {
				out = append(out, diagnostic(repoFile, loc,
					fmt.Sprintf("orchestrator entry %s takes the orchestrator's auto-mode prose over %d bytes", loc, MaxProseByte),
					"the orchestrator settings cannot be generated",
					"shorten or merge orchestrator entries"))
				over = true
			}
		}
	}
	check("allow", o.Allow)
	check("soft_deny", o.SoftDeny)
	for _, harness := range []string{"agy", "grok"} {
		h, _ := LookupHarness(harness)
		syntax := h.Orchestrator.Syntax
		for i, rule := range o.RulesFor(harness).Allow {
			loc := fmt.Sprintf("orchestrator.%s.allow[%d]", harness, i)
			if err := syntax.checkRule(rule); err != nil {
				out = append(out, diagnostic(repoFile, loc, err.Error(), "satelle orchestrate --harness "+harness+" would pass "+harness+" a rule it cannot hold", "write the rule in "+harness+"'s own syntax"))
				continue
			}
			if deny := syntax.NeverMatch(rule); deny != "" {
				out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("orchestrator %s allow rule %q matches the never-list rule %s", harness, rule, deny), "the orchestrator would be allowed what the never-list forbids", "remove or narrow the rule"))
			}
		}
	}
	return out
}
