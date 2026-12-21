package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

var declaredRoles = []map[string]string{
	{},
	{principalEnv: "orchestrator", "SATELLE_ROLE": "orchestrator", "SATELLE_ORCHESTRATOR_REVISION": "0123abc"},
	{principalEnv: "dev", "SATELLE_ROLE": "orchestrator"},
	{principalEnv: "bob"},
	{"SATELLE_ROLE": "worker"},
}

func setRoleEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range []string{principalEnv, "SATELLE_ROLE", "SATELLE_ORCHESTRATOR_REVISION"} {
		t.Setenv(k, env[k])
	}
}

func TestAC2AnInteractiveSessionActsThroughTheHubIssuedOrchestratorSessionWhateverItsEnvironmentDeclares(t *testing.T) {
	h := newSignedInHub(t)
	if err := h.f.AddPrincipal("bob", "orchestrator", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	dir := h.signIn(t, "carol")
	interactive(t, "sess-env")
	host := orchestratorHost()
	principal := factory.OrchestratorPrincipal("carol", host, "sess-env")
	for i, env := range declaredRoles {
		setRoleEnv(t, env)
		id := h.story(t, fmt.Sprintf("story %d", i))
		if err := parkCommand("park", []string{id, "--why", "hold"}, globals{dir: dir}); err != nil {
			t.Fatalf("AC2: environment %v: park: %v", env, err)
		}
		e := h.last(t, factory.OpPark, id)
		if e.Actor != principal || e.Session != "sess-env" {
			t.Fatalf("AC2: environment %v: park recorded by %s in session %s, want %s", env, e.Actor, e.Session, principal)
		}
		f, actor, err := guardedLedger(dir, "")
		if err != nil || actor != principal || f.Principal != principal {
			t.Fatalf("AC2: environment %d %v: the session acts as %q (%v), not the orchestrator session carol authorised", i, env, actor, err)
		}
	}
	for _, c := range h.commands() {
		if c.bearer == "access-carol" && c.op != factory.OpOrchestratorOpen {
			t.Fatalf("AC2: %s was sent with carol's own credential", c.op)
		}
	}
}

func TestAC4WithNoPersonSignedInAnOrchestratorCommandIsRefusedNamingTheSignIn(t *testing.T) {
	for _, k := range []string{"SATELLE_TOKEN_FILE", "SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY", orchestratorEnv} {
		t.Setenv(k, "")
	}
	interactive(t, "sess-none")
	f, err := factory.InitOwned(filepath.Join(testutil.TempDir(t), "runtime"), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "orchestrator", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	agentToken, err := hub.AddToken(f, "bob", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	joined := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.Join(t.Context(), joined, srv.URL, agentToken); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(testutil.TempDir(t), "runtime")
	if _, err := factory.InitOwned(local, "y", factory.Owner{Name: "bob", OSUser: "no-such-os-user"}); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"joined with an agent's token": joined, "local with no person mapped": local} {
		for _, env := range declaredRoles {
			setRoleEnv(t, env)
			_, _, err := guardedLedger(dir, "")
			if !errors.Is(err, errRefused) {
				t.Fatalf("AC4: %s, environment %v: the orchestrator command was not refused: %v", name, env, err)
			}
			for _, want := range []string{"only where a person with role owner or operator is signed in", "repair: such a person signs in on this machine (satelle login"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("AC4: %s, environment %v: the refusal lacks %q: %v", name, env, want, err)
				}
			}
			if strings.Contains(err.Error(), principalEnv+"=") {
				t.Fatalf("AC4: %s: the refusal names a %s repair: %v", name, principalEnv, err)
			}
		}
	}
}
