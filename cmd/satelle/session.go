package main

import (
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

const principalEnv = "SATELLE_PRINCIPAL"

var agentSessionMarkers = []string{principalEnv, "SATELLE_AGENT", "CLAUDECODE", "GEMINI_CLI", "AI_AGENT"}

func agentSession() string {
	for _, marker := range agentSessionMarkers {
		if os.Getenv(marker) != "" {
			return marker
		}
	}
	return ""
}

const principalRepair = "repair: the owner declares the session's agent (satelle principal add NAME --kind agent --roles orchestrator) and the session runs with " + principalEnv + "=NAME"

func guardedLedger(dir, actor string) (*replica.Store, string, error) {
	marker := agentSession()
	if marker == "" || os.Getenv("SATELLE_EPOCH") != "" {
		return openLedger(dir, actor)
	}
	if actor == "" {
		actor = os.Getenv(principalEnv)
	}
	if actor == "" {
		return nil, "", refused(fmt.Errorf("this is an agent session (%s is set) with no lease and no declared principal; it never acts as the host's person; %s", marker, principalRepair))
	}
	f, actor, err := openLedger(dir, actor)
	if err != nil {
		return nil, "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, "", err
	}
	if err := sessionPrincipal(s, actor, marker); err != nil {
		return nil, "", refused(err)
	}
	return f, actor, nil
}

func sessionPrincipal(s *factory.State, actor, marker string) error {
	p, declared := s.Authority[actor]
	switch {
	case !declared:
		return fmt.Errorf("this agent session's principal %q is not declared; %s", actor, principalRepair)
	case p.Person:
		return fmt.Errorf("this is an agent session (%s is set): it acts as its own agent principal, never as person %q; %s", marker, actor, principalRepair)
	}
	return nil
}
