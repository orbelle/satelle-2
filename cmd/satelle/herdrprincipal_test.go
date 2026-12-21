package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

func TestAC1AHerdrOrchestratorOnAJoinedCheckoutActsAsTheOrchestratorThroughItsTokenFile(t *testing.T) {
	f, err := factory.InitOwned(filepath.Join(testutil.TempDir(t), "runtime"), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "orchestrator", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	bobToken, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	orchToken, err := hub.AddToken(f, "bob", "orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.Join(t.Context(), dir, srv.URL, bobToken); err != nil {
		t.Fatal(err)
	}
	tokenPath := hook.OrchestratorTokenPath(dir, "orchestrator")
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath, []byte(orchToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("SATELLE_ITEM", "")
	t.Setenv("SATELLE_EPOCH", "")
	t.Setenv(principalEnv, "orchestrator")
	t.Setenv(hook.RoleEnv, "")
	t.Setenv(hook.TokenFileEnv, "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "herdr-1")
	if _, actor, err := guardedLedger(dir, ""); err != nil || actor != factory.OrchestratorPrincipal("bob", orchestratorHost(), "herdr-1") {
		t.Fatalf("AC1: without the orchestrator's exports the session acts as %q (%v), not as an orchestrator session bob authorised", actor, err)
	}

	t.Setenv(hook.RoleEnv, hook.OrchestratorRole)
	t.Setenv(hook.TokenFileEnv, tokenPath)
	for _, item := range []string{"", "sto_1"} {
		t.Setenv("SATELLE_ITEM", item)
		s, actor, err := guardedLedger(dir, "")
		if err != nil {
			t.Fatalf("AC1: SATELLE_ITEM=%q: the herdr orchestrator's exports do not open the ledger: %v", item, err)
		}
		if actor != "orchestrator" || s.Principal != "orchestrator" {
			t.Fatalf("AC1: SATELLE_ITEM=%q: the session acts as %q through %q, not the orchestrator", item, actor, s.Principal)
		}
		if err := s.Sync(t.Context(), false); err != nil {
			t.Fatalf("AC1: SATELLE_ITEM=%q: the hub refuses the orchestrator's token: %v", item, err)
		}
	}

	t.Setenv("SATELLE_ITEM", "sto_1")
	t.Setenv("SATELLE_EPOCH", "3")
	s, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Principal != "bob" {
		t.Fatalf("AC1: a leased session (SATELLE_EPOCH) took the orchestrator's principal %q", s.Principal)
	}
}
