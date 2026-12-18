package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

func agentSeedFixture(t *testing.T) *seedFixture {
	t.Helper()
	x := newSeedFixture(t)
	for name, roles := range map[string][]string{"orc": {factory.OrchestratorRole}, "op": {factory.OperatorRole}, "dev": {"developer"}} {
		if err := x.f.AddPrincipal(x.owner, name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_AGENT", "GEMINI_CLI", "GROK_SESSION_ID", "AI_AGENT"} {
		t.Setenv(k, "")
	}
	t.Setenv("CLAUDECODE", "1")
	return x
}

func untouched(t *testing.T, x *seedFixture) func(string) {
	t.Helper()
	state, err := os.ReadFile(filepath.Join(x.runtime, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	seq := sequence(t, x.f)
	return func(label string) {
		t.Helper()
		after, err := os.ReadFile(filepath.Join(x.runtime, "state.json"))
		if err != nil || !bytes.Equal(state, after) {
			t.Errorf("%s: the local ledger changed: %v", label, err)
		}
		if got := sequence(t, x.f); got != seq {
			t.Errorf("%s: the ledger moved from %d to %d", label, seq, got)
		}
		if err := hub.Empty(x.volume); err != nil {
			t.Errorf("%s: the hub changed: %v", label, err)
		}
		for _, path := range []string{filepath.Join(x.runtime, "RETIRED"), filepath.Join(x.project, backupDir), filepath.Join(x.project, "hub.local.toml")} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("%s: wrote %s", label, path)
			}
		}
	}
}

func TestAC1AC3AnAgentPrincipalRunsHubSeedCheckAndNothingChanges(t *testing.T) {
	x := agentSeedFixture(t)
	check := untouched(t, x)
	for _, principal := range []string{"orc", "op"} {
		t.Setenv(principalEnv, principal)
		out, err := stdout(t, func() error {
			return hubCommand(t.Context(), "hub", []string{"seed", x.ts.URL, "--check", "--ca", x.ca}, globals{dir: x.runtime})
		})
		if err == nil || !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "preconditions are not met; nothing was changed") {
			t.Fatalf("AC1: %s's check did not report its unmet preconditions: %v\n%s", principal, err, out)
		}
		for _, want := range []string{"checked by agent principal " + principal, "hub protocol and commands:", "met      hub ledger: awaits its owner",
			"owner principal:", "driver principal:", "seed size:"} {
			if !strings.Contains(out, want) {
				t.Errorf("AC1: %s's report lacks %q:\n%s", principal, want, out)
			}
		}
		if strings.Contains(out, "person's act") {
			t.Errorf("AC1: %s's check was refused as a person's act:\n%s", principal, out)
		}
		check("AC3: " + principal + "'s check")
	}
}

func TestAC1HubSeedCheckInAnAgentSessionNeedsOrchestratorOrOperator(t *testing.T) {
	x := agentSeedFixture(t)
	check := untouched(t, x)
	for name, c := range map[string]struct {
		principal, actor string
		want             string
	}{
		"a developer":           {"dev", "", "needs its principal to hold role orchestrator or operator"},
		"no declared principal": {"", "", "no declared principal"},
		"the host's person":     {x.owner, "", "never as person"},
		"-actor another":        {"orc", "op", "-actor op is not orc"},
	} {
		t.Setenv(principalEnv, c.principal)
		out, err := stdout(t, func() error {
			return hubCommand(t.Context(), "hub", []string{"seed", x.ts.URL, "--check", "--ca", x.ca}, globals{dir: x.runtime, actor: c.actor})
		})
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if out != "" {
			t.Errorf("%s: a refused check printed a report:\n%s", name, out)
		}
	}
	check("refused checks")
}

func TestAC2AC3TheSeedItselfIsRefusedToAnAgentPrincipalNamingTheRequest(t *testing.T) {
	x := agentSeedFixture(t)
	check := untouched(t, x)
	t.Setenv(principalEnv, "orc")
	for name, args := range map[string][]string{
		"a sign-in seed":      {"seed", x.ts.URL, "--ca", x.ca},
		"a token-file seed":   {"seed", x.ts.URL, "--token-file", x.secretFile, "--ca", x.ca},
		"a replace seed":      {"seed", x.ts.URL, "--replace-blank", "--ca", x.ca},
		"an unseeded replace": {"seed", x.ts.URL, "--replace-unseeded", "--ca", x.ca},
	} {
		_, err := stdout(t, func() error { return hubCommand(t.Context(), "hub", args, globals{dir: x.runtime}) })
		if !errors.Is(err, errRefused) {
			t.Fatalf("AC2: %s by an orchestrator was not refused: %v", name, err)
		}
		for _, want := range []string{"hub seed is a person's act", "role owner", "this is an agent session",
			"satelle ask --file F", `kind = "action"`, `act = ["hub", "seed", "URL"]`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("AC2: %s refusal lacks %q: %v", name, want, err)
			}
		}
	}
	check("AC3: refused seeds")
}
