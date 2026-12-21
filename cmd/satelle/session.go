package main

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

const principalEnv = "SATELLE_PRINCIPAL"

var agentSessionMarkers = []string{principalEnv, "SATELLE_AGENT", "SATELLE_RECOVERY", "CLAUDECODE", "GEMINI_CLI", "GROK_SESSION_ID", "AI_AGENT"}

func agentSession() string {
	for _, marker := range agentSessionMarkers {
		if os.Getenv(marker) != "" {
			return marker
		}
	}
	return ""
}

const principalRepair = "repair: a person runs satelle principal add NAME --kind agent --roles orchestrator from their own terminal (" + agentCannotGrant + "), and the session runs with " + principalEnv + "=NAME"

const ownerPerson = "a person with role owner"

func personAct(act, who string) error {
	if marker := agentSession(); marker != "" {
		return refused(fmt.Errorf("%s is a person's act and needs %s; this is an agent session (%s is set), which never acts as the host's person", act, who, marker))
	}
	return nil
}

func guardedLedger(dir, actor string) (*replica.Store, string, error) {
	marker := agentSession()
	if marker == "" {
		return openLedger(dir, actor)
	}
	f, err := openStore(dir)
	if err != nil {
		return nil, "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, "", err
	}
	if os.Getenv(orchestratorEnv) != "" && interactiveSession() {
		self, err := allocatedOrchestrator(f, s, time.Now().UnixMilli())
		if err != nil {
			return nil, "", refused(err)
		}
		return f, self, actingAs(actor, self)
	}
	if interactiveSession() {
		g, self, err := interactiveOrchestrator(f, s, dir, marker, time.Now())
		if err != nil {
			if _, declared := sessionPrincipal(s, marker, "", "", "", time.Now().UnixMilli()); declared != nil {
				err = fmt.Errorf("%w; %w", err, declared)
			}
			return nil, "", refused(err)
		}
		return g, self, actingAs(actor, self)
	}
	declared := os.Getenv(principalEnv)
	self, err := sessionPrincipal(s, marker, os.Getenv("SATELLE_ITEM"), os.Getenv("SATELLE_EPOCH"), declared, time.Now().UnixMilli())
	if err == nil && f.Local == nil && f.Principal != self {
		err = fmt.Errorf("this checkout's hub token is %s's, not %s's, this agent session's principal; %s", f.Principal, self, principalRepair)
	}
	if err != nil && declaredOrchestratorSession(s, declared) {
		g, orchestrator, oerr := interactiveOrchestrator(f, s, dir, marker, time.Now())
		if oerr != nil {
			return nil, "", refused(fmt.Errorf("%w; %w", oerr, err))
		}
		return g, orchestrator, actingAs(actor, orchestrator)
	}
	if err != nil {
		return nil, "", refused(err)
	}
	return f, self, actingAs(actor, self)
}

func noStationLease() bool {
	for _, k := range stationEnvs {
		if k != principalEnv && os.Getenv(k) != "" {
			return false
		}
	}
	return true
}

func declaredOrchestratorSession(s *factory.State, declared string) bool {
	if declared == "" || !noStationLease() {
		return false
	}
	if declared == factory.OrchestratorRole {
		return true
	}
	p, ok := s.Authority[declared]
	return ok && !p.Person && slices.Contains(p.Roles, factory.OrchestratorRole)
}

func actingAs(actor, self string) error {
	if actor != "" && actor != self {
		return refused(fmt.Errorf("-actor %s is not %s, this agent session's principal; an agent session acts only as itself", actor, self))
	}
	return nil
}

func sessionPrincipal(s *factory.State, marker, item, epoch, declared string, now int64) (string, error) {
	name, source := declared, principalEnv
	if epoch != "" {
		it := s.Items[item]
		n, err := strconv.ParseUint(epoch, 10, 64)
		if err != nil || it == nil || it.Lease == nil || it.Lease.Epoch != n || it.Lease.Until <= now {
			return "", fmt.Errorf("this agent session (%s is set) names the lease of %q at epoch %q, which is not a live lease; it never falls back to the host's person; %s", marker, item, epoch, principalRepair)
		}
		name, source = it.Lease.Owner, "the lease holder of "+item
	}
	if name == "" {
		return "", fmt.Errorf("this is an agent session (%s is set) with no lease and no declared principal; it never acts as the host's person; %s", marker, principalRepair)
	}
	p, ok := s.Authority[name]
	switch {
	case !ok:
		return "", fmt.Errorf("this agent session's principal (%s) %q is not declared; %s", source, name, principalRepair)
	case p.Person:
		return "", fmt.Errorf("this is an agent session (%s is set): it acts as its own agent principal, never as person %q (%s); %s", marker, name, source, principalRepair)
	}
	return name, nil
}
