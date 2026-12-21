package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC2ASessionDeclaringTheOrchestratorIsNamedAnOrchestratorAuthorisedByTheSignedInPerson(t *testing.T) {
	x := newHerdrFactory(t)
	if err := os.Remove(x.tokenPath); err != nil {
		t.Fatal(err)
	}
	plain := x.env("t2pl", nil)
	vars := map[string]string{PrincipalEnv: "orchestrator", RoleEnv: OrchestratorRole}
	plain.Principal, plain.Getenv = "orchestrator", func(k string) string { return vars[k] }
	herdr := x.env("t2hd", map[string]string{PrincipalEnv: "orchestrator", RoleEnv: OrchestratorRole})
	for name, env := range map[string]Env{"plain": plain, "herdr": herdr} {
		ctx := x.start(env, "ac2-"+name)
		if !strings.Contains(ctx, "orchestrator authorised by bob") {
			t.Errorf("AC2: %s: the session is not named an orchestrator authorised by bob:\n%s", name, ctx)
		}
		for _, never := range []string{"satelle hub token add", "not a declared agent principal", "acts as agent principal orchestrator"} {
			if strings.Contains(ctx, never) {
				t.Errorf("AC2: %s: the context says %q:\n%s", name, never, ctx)
			}
		}
	}
	if ctx := x.start(plain, "ac2-plain"); !strings.Contains(ctx, AuthorisedOrchestratorLine("bob")) {
		t.Errorf("AC2: plain: the context lacks the orchestrator line:\n%s", ctx)
	}

	leased := x.env("t2ls", nil)
	leasedVars := map[string]string{PrincipalEnv: "orchestrator", "SATELLE_ITEM": "sto_1", "SATELLE_EPOCH": "1"}
	leased.Principal, leased.Getenv = "orchestrator", func(k string) string { return leasedVars[k] }
	if ctx := x.start(leased, "ac2-leased"); strings.Contains(ctx, "orchestrator authorised by") {
		t.Errorf("AC2: a session under an item lease was named an orchestrator:\n%s", ctx)
	}
}

func fakeSatelle(t *testing.T, version string) string {
	t.Helper()
	path := filepath.Join(testutil.TempDir(t), "satelle")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'satelle "+version+" (schema 3) commit 0 dev'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAC3ASessionStartNamesASatelleBinOlderThanTheHooksBinaryAndTheRepair(t *testing.T) {
	r := newRepo(t)
	hooks := filepath.Join(testutil.TempDir(t), "satelle-hooks")
	stale, current := fakeSatelle(t, "2.2.79"), fakeSatelle(t, "2.2.240")
	r.env.Binary, r.env.Version = hooks, "2.2.237"
	bin := stale
	r.env.Getenv = func(k string) string {
		if k == BinEnv {
			return bin
		}
		return ""
	}
	ctx := context(t, r.run("SessionStart", "ac3-stale", map[string]any{"source": "startup"}), "SessionStart")
	for _, want := range []string{BinEnv + " names " + stale, "satelle 2.2.79", "satelle 2.2.237", hooks, "Repair:", BinEnv + "=" + hooks} {
		if !strings.Contains(ctx, want) {
			t.Errorf("AC3: the context lacks %q:\n%s", want, ctx)
		}
	}
	bin = current
	if ctx := context(t, r.run("SessionStart", "ac3-current", map[string]any{"source": "startup"}), "SessionStart"); strings.Contains(ctx, BinEnv+" names") {
		t.Errorf("AC3: a newer %s was named stale:\n%s", BinEnv, ctx)
	}
}
