package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestAC4LeastRolesComeFromThePolicyAndOnlyRise(t *testing.T) {
	p := Process{}
	p.Orchestrator.LeastRoles = map[string]string{"story confirm": RoleOwner, "story cancel": RoleOwner}
	if slices.ContainsFunc(p.GuardsOf(RoleOrchestrator), func(g Guard) bool { return g.Command == "story confirm" || g.Command == "story cancel" }) {
		t.Fatalf("AC4: a least role the policy raised stays orchestrator: %v", p.GuardsOf(RoleOrchestrator))
	}
	if !slices.Contains(p.PersonCommands(), "satelle story confirm") {
		t.Fatalf("AC4: a command raised to owner is not named for the owner: %v", p.PersonCommands())
	}
	if ds := p.leastRoleDiagnostics(); len(ds) != 0 {
		t.Fatalf("AC4: raising a least role is diagnosed: %v", ds)
	}
	for cmd, role := range map[string]string{"story close": RoleOrchestrator, "status": RoleOrchestrator, "land": "admin"} {
		q := Process{}
		q.Orchestrator.LeastRoles = map[string]string{cmd: role}
		if ds := q.leastRoleDiagnostics(); !ds.HasErrors() {
			t.Errorf("AC4: least_roles %q = %q is not refused", cmd, role)
		}
		if g, _ := LeastRole(q.Guards(), Invocation{Argv: append([]string{"satelle"}, strings.Fields(cmd)...)}); cmd == "story close" && g.Role != RoleOwner {
			t.Errorf("AC4: a policy lowered satelle story close to %s", g.Role)
		}
	}
}

func TestAC4CommandsRaisedToOwnerLeaveTheGeneratedAllow(t *testing.T) {
	p := Process{}
	p.Orchestrator.LeastRoles = map[string]string{"land": RoleOwner, "park": RoleOwner, "unpark": RoleOwner, "story new": RoleOwner}
	rules := strings.Join(p.OrchestratorAllowRules("claude"), "\n")
	prose := strings.Join(p.OrchestratorAllowProse(), "\n")
	for _, cmd := range []string{"satelle land *", "satelle park *", "satelle unpark *", "satelle story new *"} {
		if strings.Contains(rules, cmd) || strings.Contains(prose, "`"+cmd+"`") {
			t.Errorf("AC4: %s, raised to owner, stays on the generated allow:\n%s\n%s", cmd, rules, prose)
		}
		if !p.PersonPattern(cmd) {
			t.Errorf("AC4: %s, raised to owner, is not a person's pattern", cmd)
		}
	}
	if !strings.Contains(prose, "`satelle status`") || (Process{}).PersonPattern("satelle land *") {
		t.Fatalf("AC4: the unraised commands left the generated allow:\n%s", prose)
	}
}

func TestAC4EveryOrchestratorGuardRaisedToOwnerLeavesNoEntryAndNoRepeat(t *testing.T) {
	p := Process{}
	p.Orchestrator.LeastRoles = map[string]string{}
	for _, g := range (Process{}).GuardsOf(RoleOrchestrator) {
		p.Orchestrator.LeastRoles[g.Command] = RoleOwner
	}
	if ds := p.leastRoleDiagnostics(); ds.HasErrors() {
		t.Fatalf("AC4: raising every orchestrator guard is refused: %v", ds)
	}
	if cmds := p.OrchestratorCommands(); len(cmds) != 0 {
		t.Fatalf("AC4: orchestrator commands remain: %v", cmds)
	}
	if e := p.orchestratorLeastRoleEntry(); e != "" {
		t.Fatalf("AC4: an empty least-role entry is generated: %q", e)
	}
	prose := strings.Join(p.OrchestratorAllowProse(), "\n")
	if strings.Contains(prose, "least role is orchestrator") {
		t.Fatalf("AC4: the allow names orchestrator commands it no longer holds:\n%s", prose)
	}
	person := p.PersonCommands()
	for i, c := range person {
		if slices.Contains(person[i+1:], c) {
			t.Errorf("AC5: %s is named twice for the owner: %v", c, person)
		}
	}
	for _, cmd := range []string{"satelle policy apply", "satelle story cancel"} {
		if !slices.Contains(person, cmd) {
			t.Errorf("AC5: %s, raised to owner, is not named for the owner: %v", cmd, person)
		}
	}
}

func TestAC5ALeastRoleIsReadAsTheShellAndTheCLIReadTheCommand(t *testing.T) {
	for command, want := range map[string]string{
		"satelle policy apply --cancel":                                                  RoleOwner,
		"satelle policy apply -cancel":                                                   RoleOwner,
		"satelle policy apply '--cancel'":                                                RoleOwner,
		`satelle policy apply "--cancel" --why x`:                                        RoleOwner,
		`satelle policy apply --c""ancel`:                                                RoleOwner,
		"satelle policy apply --cancel=1":                                                RoleOwner,
		"satelle policy apply abc":                                                       RoleOwner,
		"SATELLE_ITEM=sto_1 satelle policy apply abc":                                    RoleOrchestrator,
		"SATELLE_ITEM=sto_1 satelle policy apply abc --cancel":                           RoleOwner,
		"satelle story cancel sto_1 --why x":                                             RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by sto_2":                       RoleOrchestrator,
		"satelle story cancel sto_1 --why x --landed-at=abc":                             RoleOrchestrator,
		"satelle story cancel sto_1 --why 'a --superseded-by b'":                         RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by":                             RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by '   '":                       RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by='  '":                        RoleOrchestrator,
		"satelle story cancel sto_1 --why x --landed-at ' '":                             RoleOrchestrator,
		"satelle story cancel sto_1 -- --superseded-by sto_2":                            RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by sto_2 --superseded-by ''":    RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by sto_2 --superseded-by='   '": RoleOrchestrator,
		"satelle story cancel sto_1 --why x --landed-at abc --landed-at":                 RoleOrchestrator,
		"satelle story cancel sto_1 --why x --superseded-by '' --superseded-by sto_2":    RoleOrchestrator,
		"/usr/bin/satelle story close sto_1":                                             RoleOwner,
		`satelle 'story' close sto_1`:                                                    RoleOwner,
		"satelle hub grants ls":                                                          RoleOwner,
		"satelle story stale keep --why x sto_1":                                         RoleOwner,
		"satelle story import-1x f --member m":                                           RoleOwner,
		"satelle land cnd_1":                                                             RoleOrchestrator,
		"satelle candidate close cnd_1 --why x":                                          RoleOrchestrator,
		"satelle request close req_1 --why x":                                            RoleOrchestrator,
		"satelle story new --title x":                                                    RoleIntake,
	} {
		words, ok := ShellWords(command)
		if !ok {
			t.Errorf("AC5: %q does not parse", command)
			continue
		}
		g, ok := LeastRole(Guards, ParseInvocation(words))
		if !ok || g.Role != want {
			t.Errorf("AC5: %q has least role %q (%v), want %s", command, g.Role, ok, want)
		}
	}
	for _, command := range []string{
		"satelle policy apply --{cancel,x}",
		"satelle story cancel x --why y # --superseded-by z",
		"satelle land $(id)",
		"satelle land `id`",
		`satelle land "$X"`,
		"satelle land 'x",
		"satelle land c*",
		"satelle land x; id",
	} {
		if _, ok := ShellWords(command); ok {
			t.Errorf("AC5: %q, which the shell expands, parses as plain words", command)
		}
	}
}
