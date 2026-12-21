package main

import (
	"errors"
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

func TestAC1ASessionDeclaringTheOrchestratorWhereAPersonIsSignedInActsThroughAHubIssuedOrchestratorSession(t *testing.T) {
	for _, declared := range []string{"orchestrator", "orc"} {
		t.Run(declared, func(t *testing.T) {
			h := newSignedInHub(t)
			if err := h.f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
				t.Fatal(err)
			}
			dir := h.signIn(t, "bob")
			id := h.story(t, "held")
			session := "declared-" + declared
			interactive(t, session)
			t.Setenv(principalEnv, declared)
			t.Setenv("SATELLE_ROLE", factory.OrchestratorRole)
			if err := parkCommand("park", []string{id, "--why", "hold"}, globals{dir: dir}); err != nil {
				t.Fatalf("AC1: SATELLE_PRINCIPAL=%s: park: %v", declared, err)
			}
			host := orchestratorHost()
			principal := factory.OrchestratorPrincipal("bob", host, session)
			if e := h.last(t, factory.OpPark, id); e.Actor != principal || e.Session != session {
				t.Fatalf("AC1: park recorded by %s in session %s, want %s in %s", e.Actor, e.Session, principal, session)
			}
			if open := h.last(t, factory.OpOrchestratorOpen, ""); open.Actor != "bob" || open.Subject != principal {
				t.Fatalf("AC1: the orchestrator session was opened by %s for %s, want bob for %s", open.Actor, open.Subject, principal)
			}
			for _, c := range h.commands() {
				if c.op == factory.OpOrchestratorOpen && c.bearer != "access-bob" {
					t.Fatal("AC1: the open was not authorised by bob's sign-in")
				}
				if c.op == factory.OpPark && c.bearer == "access-bob" {
					t.Fatal("AC1: the park was sent with bob's own credential")
				}
			}
		})
	}
}

func TestAC4ASessionDeclaringTheOrchestratorWithNoPersonSignedInAndNoOrchestratorTokenIsRefused(t *testing.T) {
	for _, k := range []string{"SATELLE_TOKEN_FILE", "SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "SATELLE_RECOVERY", orchestratorEnv, "SATELLE_SESSION"} {
		t.Setenv(k, "")
	}
	t.Setenv("XDG_CONFIG_HOME", testutil.TempDir(t))
	f, err := factory.InitOwned(filepath.Join(testutil.TempDir(t), "runtime"), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	it, err := f.NewStory("bob", factory.StoryFile{Title: "held"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "dev")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.Join(t.Context(), dir, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	interactive(t, "unsigned")
	t.Setenv(principalEnv, "orchestrator")
	err = parkCommand("park", []string{it.ID, "--why", "hold"}, globals{dir: dir})
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "signed in") {
		t.Fatalf("AC4: with no person signed in the session was not refused: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Orchestrators) != 0 || s.Items[it.ID].Hold != nil {
		t.Fatalf("AC4: the refused session opened %v or parked %s", s.Orchestrators, it.ID)
	}
}
