package hook

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

const (
	HerdrTerminalEnv = "HC_TERMINAL_ID"
	ClaudeEnvFileEnv = "CLAUDE_ENV_FILE"
	PrincipalEnv     = "SATELLE_PRINCIPAL"
	TokenFileEnv     = "SATELLE_TOKEN_FILE"
)

type Herdr struct {
	Terminal, Principal, Revision string
	Role                          string
	Joined                        bool
	TokenFile, TokenMissing       string
	Authoriser                    string
	Allow, Person, Hosts          []string
	Guards                        []kernel.Guard
}

func OrchestratorPrincipal(s *factory.State, declared, policy string) string {
	holds := func(name string) bool {
		p, ok := s.Authority[name]
		return ok && !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole)
	}
	for _, name := range []string{declared, policy} {
		if name != "" && holds(name) {
			return name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Authority)) {
		if holds(name) {
			return name
		}
	}
	return ""
}

func OrchestratorTokenPath(runtime, principal string) string {
	return filepath.Join(runtime, "credentials", "principal-"+principal)
}

func OrchestratorAllowList(p *policy.Policy, hosts []string, self, principal string) []string {
	var out []string
	add := func(cmd string) {
		if cmd != "" && !slices.Contains(out, cmd) && kernel.NeverDenies(cmd) == "" && !p.PersonPattern(cmd) {
			out = append(out, cmd)
		}
	}
	for _, cmd := range p.OrchestratorAllowCommands() {
		add(cmd)
	}
	for _, cmd := range kernel.JoinedHostCommands(hosts, self, principal) {
		add(cmd)
	}
	return out
}

func (z Herdr) exports() [][2]string {
	vars := [][2]string{{RoleEnv, OrchestratorRole}, {PrincipalEnv, z.Principal}, {OrchestratorRevisionEnv, z.Revision}}
	if z.TokenFile != "" {
		vars = append(vars, [2]string{TokenFileEnv, z.TokenFile})
	}
	return vars
}

func (z Herdr) Exports() string {
	var b strings.Builder
	for _, v := range z.exports() {
		fmt.Fprintf(&b, "export %s=%s\n", v[0], shellQuote(v[1]))
	}
	return b.String()
}

func (z Herdr) Prefix() string {
	var words []string
	for _, v := range z.exports() {
		words = append(words, v[0]+"="+shellQuote(v[1]))
	}
	return strings.Join(words, " ")
}

func (z Herdr) withoutPrefix(words []string) []string {
	vars := z.exports()
	if len(words) < len(vars) {
		return words
	}
	for i, v := range vars {
		if words[i] != v[0]+"="+v[1] {
			return words
		}
	}
	return words[len(vars):]
}

func (z Herdr) conditionEnv(name, value string) bool {
	if value == "" || strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.") != "" {
		return false
	}
	return slices.ContainsFunc(z.Guards, func(g kernel.Guard) bool { return slices.Contains(g.With, name+"=") })
}

func (z Herdr) Allows(command string) bool {
	return z.allows(command, true)
}

func (z Herdr) allows(command string, outer bool) bool {
	if !kernel.SimpleCommand(command) || kernel.NeverDenies(strings.Join(strings.Fields(command), " ")) != "" {
		return false
	}
	words, ok := kernel.ShellWords(command)
	if !ok {
		return false
	}
	inv := kernel.ParseInvocation(z.withoutPrefix(words))
	if len(inv.Argv) == 0 {
		return false
	}
	for name, value := range inv.Env {
		if !z.conditionEnv(name, value) {
			return false
		}
	}
	c := strings.Join(append(envWords(inv.Env), inv.Argv...), " ")
	if kernel.NeverDenies(c) != "" {
		return false
	}
	if _, person := kernel.PersonGuard(z.Guards, inv); person {
		return false
	}
	if inv.Argv[0] == "hc" && len(inv.Argv) > 1 && inv.Argv[1] == "exec" {
		rest := inv.Argv[2:]
		if !outer || len(inv.Env) > 0 || len(rest) < 3 || rest[0] != "--on" || !slices.Contains(z.Hosts, rest[1]) {
			return false
		}
		inner := strings.Join(rest[2:], " ")
		if again, ok := kernel.ShellWords(inner); !ok || len(rest) > 3 && !slices.Equal(again, rest[2:]) {
			return false
		}
		return z.allows(inner, false)
	}
	if inv.Argv[0] == "hc" && !outer {
		return false
	}
	return slices.ContainsFunc(z.Allow, func(rule string) bool { return kernel.RuleMatches(rule, c) })
}

func envWords(env map[string]string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(env)) {
		out = append(out, name+"="+env[name])
	}
	return out
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (z Herdr) Brief(envFile bool) string {
	var b strings.Builder
	acts := "agent principal " + z.Principal
	if z.Authoriser != "" {
		acts = "an orchestrator authorised by " + z.Authoriser
	}
	fmt.Fprintf(&b, "This session is the factory's orchestrator, started in herdr terminal %s in the control checkout with no satelle orchestrate: it acts as %s with the allow list of applied revision %s, and every herdr sub-agent it starts in this checkout starts the same way.\n", z.Terminal, acts, short(z.Revision))
	if z.Role != "" {
		fmt.Fprintf(&b, "%s\n", strings.TrimSpace(z.Role))
	}
	switch {
	case !z.Joined:
		b.WriteString("This factory's ledger is local to this host, so its commands need no hub token.\n")
	case z.TokenFile != "":
		fmt.Fprintf(&b, "Its commands reach the hub with principal %s's token file %s (%s).\n", z.Principal, z.TokenFile, TokenFileEnv)
	case z.Authoriser != "":
		fmt.Fprintf(&b, "No token of principal %s is on this host, and none is needed: %s is signed in on this machine, so this session is an orchestrator authorised by %s, and its commands reach the hub through the orchestrator session the hub issues on %s's sign-in.\n", z.Principal, z.Authoriser, z.Authoriser, z.Authoriser)
	case z.TokenMissing != "":
		fmt.Fprintf(&b, "No token of principal %s is on this host, so the hub refuses its commands as another principal's: name for the owner to run satelle hub token add %s and save the bearer it prints to %s (mode 0600).\n", z.Principal, z.Principal, z.TokenMissing)
	default:
		fmt.Fprintf(&b, "This checkout's own hub credential is principal %s's.\n", z.Principal)
	}
	if !envFile {
		fmt.Fprintf(&b, "Claude Code gave this session no %s, so its shell does not carry the orchestrator's environment: prefix each satelle command with %s, exactly, and the allow list below holds the command with that prefix too.\n", ClaudeEnvFileEnv, z.Prefix())
	}
	if len(z.Hosts) > 0 {
		fmt.Fprintf(&b, "On the joined hosts (%s), hc send reaches only the herdr terminal named %s, that host's orchestrator (started there with hc run --name %s), and hc exec --on HOST runs only a command this allow list holds itself, never a person's command or another hc.\n", strings.Join(z.Hosts, ", "), z.Principal, z.Principal)
	}
	fmt.Fprintf(&b, "Allowed without asking: %s.\n", strings.Join(z.Allow, ", "))
	fmt.Fprintf(&b, "Commands whose least role is a person, which this session never runs and names for the owner to run with their arguments: %s.\n", strings.Join(z.Person, ", "))
	return b.String()
}

func (h *handler) herdr(pol applied, state *factory.State) (Herdr, bool) {
	if h.herdrDone {
		return h.herdrSession, h.herdrSession.Principal != ""
	}
	h.herdrDone = true
	if h.Getenv == nil || pol.p == nil || state == nil {
		return Herdr{}, false
	}
	term := h.Getenv(HerdrTerminalEnv)
	if term == "" || h.Item != "" || h.Member != "" || h.Launch.Item != "" || h.Getenv("SATELLE_ITEM") != "" {
		return Herdr{}, false
	}
	if filepath.Clean(h.Root) != filepath.Clean(h.control()) {
		return Herdr{}, false
	}
	if _, _, ok := worktree.ReadPointer(h.Root); ok {
		return Herdr{}, false
	}
	principal := OrchestratorPrincipal(state, h.Getenv(PrincipalEnv), pol.p.Orchestrator.Principal)
	if principal == "" {
		return Herdr{}, false
	}
	hosts := slices.Collect(maps.Keys(state.Drivers))
	z := Herdr{Terminal: term, Principal: principal, Revision: pol.rev, Role: pol.p.Orchestrator.Role, Joined: h.f.Local == nil,
		Person: pol.p.PersonCommands(), Guards: pol.p.Guards(), Hosts: kernel.JoinedHosts(hosts, h.Host)}
	if z.Joined && h.f.Principal != principal {
		path := OrchestratorTokenPath(h.runtime(), principal)
		if _, err := os.Stat(path); err == nil {
			z.TokenFile = path
		} else if person := h.authoriser(state, principal, false); person != "" {
			z.Authoriser = person
		} else {
			z.TokenMissing = path
		}
	}
	z.Allow = OrchestratorAllowList(pol.p, hosts, h.Host, principal)
	h.herdrSession = z
	return z, true
}

func (h *handler) exportHerdr(z Herdr) error {
	path := h.Getenv(ClaudeEnvFileEnv)
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(z.Exports())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (h *handler) herdrAllow() ([]byte, error) {
	if h.in.ToolName != "Bash" || h.Getenv == nil || h.Getenv(HerdrTerminalEnv) == "" {
		return nil, nil
	}
	var ti toolInput
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil {
		return nil, err
	}
	pol := h.policy()
	state, err := h.f.Snapshot()
	if err != nil {
		return nil, err
	}
	z, ok := h.herdr(pol, state)
	if !ok || !z.Allows(ti.Command) {
		return nil, nil
	}
	return Allow(fmt.Sprintf("Satelle: on the orchestrator allow list of applied revision %s for principal %s", short(z.Revision), z.Principal)), nil
}

func Allow(reason string) []byte {
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": "allow", "permissionDecisionReason": reason}})
	return b
}
