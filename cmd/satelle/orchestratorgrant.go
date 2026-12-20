package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
)

const orchestratorName = hook.OrchestratorPrincipal

const agentCannotGrant = "an agent session cannot run it: granting a principal is a person's act"

func orchestratorGrant(s *factory.State) (kernel.Principal, bool) {
	if s == nil || !s.Blank {
		return kernel.Principal{}, false
	}
	for _, p := range s.Authority {
		if !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole) {
			return kernel.Principal{}, false
		}
	}
	grant := kernel.Principal{Roles: []string{factory.OrchestratorRole}}
	if have, ok := s.Authority[orchestratorName]; ok && !have.Person {
		grant.Roles = append(slices.Clone(have.Roles), factory.OrchestratorRole)
	}
	return grant, true
}

func orchestratorCommand(grant kernel.Principal) string {
	return fmt.Sprintf("satelle principal add %s --kind agent --roles %s", orchestratorName, strings.Join(grant.Roles, ","))
}

func (h *factoryHost) orchestratorChecks() []hostCheck {
	grant, missing := orchestratorGrant(h.state)
	if !missing {
		return nil
	}
	return []hostCheck{warn("principal", orchestratorName,
		"no agent principal holds role orchestrator, so an orchestrator session's commands are refused (\"no declared principal\"); an advisory, since a factory may run with no orchestrator",
		fmt.Sprintf("a person runs %s from their own terminal (%s), and the orchestrator session runs with %s=%s", orchestratorCommand(grant), agentCannotGrant, principalEnv, orchestratorName))}
}

func orchestratorStep(grant kernel.Principal) string {
	return orchestratorCommand(grant) + "   a person grants the orchestrator session its principal (" + agentCannotGrant + ")"
}

func setupAsker(tty bool, in io.Reader) func(string) bool {
	if agentSession() != "" || !tty {
		return nil
	}
	reader := bufio.NewReader(in)
	return func(question string) bool {
		fmt.Printf("%s [y/N] ", question)
		line, _ := reader.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes"
	}
}

func stdinAsker() func(string) bool {
	return setupAsker(term.IsTerminal(int(os.Stdin.Fd())), os.Stdin)
}

func (r *setupRun) orchestrator() {
	const step = "orchestrator"
	f, actor, err := r.openLedger()
	if err != nil {
		r.report(step, resultFailed, err.Error())
		return
	}
	state, err := f.Snapshot()
	if err != nil {
		r.report(step, resultFailed, err.Error())
		return
	}
	grant, missing := orchestratorGrant(state)
	if !missing {
		return
	}
	command := orchestratorCommand(grant)
	if r.ask == nil {
		r.report(step, resultSkipped, fmt.Sprintf("no agent principal holds role orchestrator, so an orchestrator session's commands are refused; a person runs %s from their own terminal (%s)", command, agentCannotGrant))
		return
	}
	if !r.ask(fmt.Sprintf("No agent principal holds role orchestrator, so an orchestrator session's commands are refused. Grant it now (%s)?", command)) {
		r.report(step, resultSkipped, "not granted; a person runs "+command+" to grant it later")
		return
	}
	if err := f.AddPrincipal(actor, orchestratorName, grant); err != nil {
		r.report(step, resultFailed, fmt.Sprintf("granting %s as %s failed: %v; a person with role owner runs %s", orchestratorName, actor, err, command))
		return
	}
	r.report(step, resultDone, fmt.Sprintf("granted %s (agent %s) by %s; an orchestrator session runs with %s=%s", orchestratorName, strings.Join(grant.Roles, ","), actor, principalEnv, orchestratorName))
}
