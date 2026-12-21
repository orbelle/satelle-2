package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
)

const orchestratorEnv = "SATELLE_ORCHESTRATOR"

const signInRepair = "repair: such a person signs in on this machine (satelle login HUB on a joined checkout; on a local ledger, the OS user mapped to them)"

var harnessSessionEnvs = []string{"CLAUDE_CODE_SESSION_ID", "GEMINI_SESSION_ID", "GROK_SESSION_ID", "SATELLE_SESSION"}

var stationEnvs = []string{"SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY"}

func interactiveSession() bool {
	for _, k := range stationEnvs {
		if os.Getenv(k) != "" {
			return false
		}
	}
	return true
}

func harnessSession(marker string) string {
	for _, k := range harnessSessionEnvs {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return marker
}

func orchestratorHost() string {
	host, _ := os.Hostname()
	return cmp.Or(host, hub.HostLabel())
}

func signedInPerson(f *replica.Store) (string, error) {
	if f.Local != nil {
		return principalForOSUser(f)
	}
	return f.Principal, nil
}

func orchestratorCredentialPath(dir, principal string) string {
	return filepath.Join(dir, "orchestrator", "sessions", strings.ReplaceAll(principal, ":", "-"))
}

func allocatedOrchestrator(f *replica.Store, s *factory.State, now int64) (string, error) {
	principal, token := os.Getenv(orchestratorEnv), os.Getenv("SATELLE_TOKEN_FILE")
	if f.Local == nil && token == "" {
		return "", fmt.Errorf("%s=%s names a worker's orchestrator session but SATELLE_TOKEN_FILE names no session credential", orchestratorEnv, principal)
	}
	if err := s.OrchestratorLapsed(principal, now); err != nil {
		return "", err
	}
	if s.Orchestrators[principal] == nil {
		return "", fmt.Errorf("%s=%s names no orchestrator session", orchestratorEnv, principal)
	}
	f.ActAs(principal)
	return principal, nil
}

func interactiveOrchestrator(f *replica.Store, s *factory.State, dir, marker string, now time.Time) (*replica.Store, string, error) {
	person, err := signedInPerson(f)
	if err != nil {
		return nil, "", fmt.Errorf("this interactive agent session (%s is set) runs as an orchestrator only where a person with role %s is signed in, and none is (%w); it never acts as the host's person: %s", marker, strings.Join(factory.OrchestratorSignInRoles, " or "), err, signInRepair)
	}
	if !s.PersonSignIn(person) {
		return nil, "", fmt.Errorf("this interactive agent session (%s is set) runs as an orchestrator only where a person with role %s is signed in, and %q is not one; it never acts as the person: %s, or run a station's command under its lease", marker, strings.Join(factory.OrchestratorSignInRoles, " or "), person, signInRepair)
	}
	host, session := orchestratorHost(), harnessSession(marker)
	principal := factory.OrchestratorPrincipal(person, host, session)
	at := now.UnixMilli()
	o := s.Orchestrators[principal]
	due := !o.Live(at) || o.Until-at < factory.OrchestratorLive.Milliseconds()/2
	if f.Local != nil {
		f.Origin.Session = session
		if due {
			if _, err := f.OpenOrchestrator(person, hub.OrchestratorArgs{Host: host, Session: session}); err != nil {
				return nil, "", fmt.Errorf("opening this session's orchestrator session: %w", err)
			}
		}
		return f, principal, nil
	}
	path := orchestratorCredentialPath(dir, principal)
	if _, err := os.Stat(path); err == nil && o.Live(at) {
		f.UseCredential(path, principal)
		if !due {
			return f, principal, nil
		}
		if _, err := f.RenewOrchestrator(principal); err == nil {
			return f, principal, nil
		}
		if f, err = openStore(dir); err != nil {
			return nil, "", err
		}
	}
	g, err := f.OpenOrchestrator(person, hub.OrchestratorArgs{Host: host, Session: session})
	if err != nil {
		return nil, "", fmt.Errorf("the hub opened no orchestrator session for this agent session on %s, authorised by %s: %w", host, person, err)
	}
	if err := writeCredential(path, g.Token); err != nil {
		return nil, "", err
	}
	f.UseCredential(path, g.Principal)
	return f, g.Principal, nil
}

func writeCredential(path, token string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".credential-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(token)
	if err = errors.Join(err, tmp.Chmod(0o600), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
