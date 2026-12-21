package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
)

var HeadlessEnvs = []string{"SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY", "SATELLE_ORCHESTRATOR"}

type SignedInOrchestrator struct {
	Person, Principal, Terminal, Peer, Revision string
	Role                                        string
	Allow, PersonCommands, Hosts                []string
	Guards                                      []kernel.Guard
}

func PeerTerminal(s *factory.State, policy string) string {
	holds := func(name string) bool {
		p, ok := s.Authority[name]
		return ok && !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole)
	}
	if policy != "" && holds(policy) {
		return policy
	}
	for _, name := range slices.Sorted(maps.Keys(s.Authority)) {
		if holds(name) {
			return name
		}
	}
	return ""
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

func (z SignedInOrchestrator) conditionEnv(name, value string) bool {
	if value == "" || strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.") != "" {
		return false
	}
	return slices.ContainsFunc(z.Guards, func(g kernel.Guard) bool { return slices.Contains(g.With, name+"=") })
}

func (z SignedInOrchestrator) Allows(command string) bool {
	return z.allows(command, true)
}

func (z SignedInOrchestrator) allows(command string, outer bool) bool {
	if !kernel.SimpleCommand(command) || kernel.NeverDenies(strings.Join(strings.Fields(command), " ")) != "" {
		return false
	}
	words, ok := kernel.ShellWords(command)
	if !ok {
		return false
	}
	inv := kernel.ParseInvocation(words)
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

func (z SignedInOrchestrator) Brief() string {
	var b strings.Builder
	fmt.Fprintf(&b, "This session is an orchestrator of the factory, authorised by %s, who is signed in on this machine with role %s: it is an interactive session outside every item lease, and no environment variable, launcher or settings file makes it one. ", z.Person, strings.Join(factory.OrchestratorSignInRoles, " or "))
	fmt.Fprintf(&b, "At its first guarded command the hub opens its orchestrator session %s on %s's sign-in and issues it its own session credential, which every later command carries; it needs no orchestrator token, and it never acts as %s.\n", z.Principal, z.Person, z.Person)
	if z.Terminal == "" {
		return b.String()
	}
	fmt.Fprintf(&b, "It runs in herdr terminal %s in the control checkout with the allow list of applied revision %s, and every herdr sub-agent it starts in this checkout is an orchestrator the same way.\n", z.Terminal, short(z.Revision))
	if z.Role != "" {
		fmt.Fprintf(&b, "%s\n", strings.TrimSpace(z.Role))
	}
	if len(z.Hosts) > 0 && z.Peer != "" {
		fmt.Fprintf(&b, "On the joined hosts (%s), hc send reaches only the herdr terminal named %s, that host's orchestrator (started there with hc run --name %s), and hc exec --on HOST runs only a command this allow list holds itself, never a person's command or another hc.\n", strings.Join(z.Hosts, ", "), z.Peer, z.Peer)
	} else if len(z.Hosts) > 0 {
		fmt.Fprintf(&b, "On the joined hosts (%s), hc exec --on HOST runs only a command this allow list holds itself, never a person's command or another hc.\n", strings.Join(z.Hosts, ", "))
	}
	fmt.Fprintf(&b, "Allowed without asking: %s.\n", strings.Join(z.Allow, ", "))
	fmt.Fprintf(&b, "Commands whose least role is a person, which this session never runs and names for the owner to run with their arguments: %s.\n", strings.Join(z.PersonCommands, ", "))
	return b.String()
}

func (h *handler) leased() bool {
	if h.Item != "" || h.Member != "" || h.Launch.Item != "" {
		return true
	}
	if h.Getenv == nil {
		return false
	}
	return slices.ContainsFunc(HeadlessEnvs, func(k string) bool { return h.Getenv(k) != "" })
}

func (h *handler) signedIn() (string, error) {
	if h.f.Local == nil {
		return h.f.Principal, nil
	}
	if h.SignedIn == nil {
		return "", errors.New("no person is mapped to this machine's user")
	}
	return h.SignedIn(h.f)
}

func (h *handler) orchestrator(pol applied, state *factory.State) (SignedInOrchestrator, bool) {
	if h.orchestratorDone {
		return h.orchestratorSession, h.orchestratorSession.Person != ""
	}
	h.orchestratorDone = true
	if h.leased() {
		return SignedInOrchestrator{}, false
	}
	if state == nil {
		h.orchestratorSkipped = "the factory state could not be read, so no sign-in was checked"
		return SignedInOrchestrator{}, false
	}
	if filepath.Clean(h.Root) != filepath.Clean(h.control()) {
		h.orchestratorSkipped = "this checkout is not the control checkout " + h.control() + ", where an orchestrator session starts"
		return SignedInOrchestrator{}, false
	}
	if _, _, ok := worktree.ReadPointer(h.Root); ok {
		h.orchestratorSkipped = "this checkout is a story worktree, and an orchestrator session starts in the control checkout"
		return SignedInOrchestrator{}, false
	}
	person, err := h.signedIn()
	switch {
	case err != nil:
		h.signInMissing = err.Error()
	case person == "":
		h.signInMissing = "no person is signed in"
	case !state.PersonSignIn(person):
		h.signInMissing = person + " is signed in with neither role"
	}
	if h.signInMissing != "" {
		return SignedInOrchestrator{}, false
	}
	z := SignedInOrchestrator{Person: person, Principal: factory.OrchestratorPrincipal(person, h.Host, h.in.SessionID), Revision: pol.rev}
	if h.Getenv != nil {
		z.Terminal = h.Getenv(HerdrTerminalEnv)
	}
	if z.Terminal != "" && pol.p != nil {
		hosts := slices.Collect(maps.Keys(state.Drivers))
		z.Role, z.PersonCommands, z.Guards = pol.p.Orchestrator.Role, pol.p.PersonCommands(), pol.p.Guards()
		z.Hosts = kernel.JoinedHosts(hosts, h.Host)
		z.Peer = PeerTerminal(state, pol.p.Orchestrator.Principal)
		z.Allow = OrchestratorAllowList(pol.p, hosts, h.Host, z.Peer)
	}
	h.orchestratorSession = z
	return z, true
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
	z, ok := h.orchestrator(pol, state)
	if !ok || z.Terminal == "" || !z.Allows(ti.Command) {
		return nil, nil
	}
	return Allow(fmt.Sprintf("Satelle: on the orchestrator allow list of applied revision %s for the orchestrator authorised by %s", short(z.Revision), z.Person)), nil
}

func Allow(reason string) []byte {
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": "allow", "permissionDecisionReason": reason}})
	return b
}
