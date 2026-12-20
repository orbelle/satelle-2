package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hook"
)

type controlSettings struct {
	AutoMode struct {
		Allow []string `json:"allow"`
	} `json:"autoMode"`
	Env         map[string]string `json:"env"`
	Permissions struct {
		DefaultMode string `json:"defaultMode"`
	} `json:"permissions"`
}

func (f *orchFactory) controlSettings() controlSettings {
	f.t.Helper()
	b, err := os.ReadFile(hook.LocalSettingsPath(f.repo))
	if err != nil {
		f.t.Fatal(err)
	}
	var s controlSettings
	if err := json.Unmarshal(b, &s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestAC1InstallStartsEverySessionInTheControlCheckoutAsTheOrchestrator(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.cli("claude", fakeClaude)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	s := f.controlSettings()
	if s.Env[hook.RoleEnv] != hook.OrchestratorRole || s.Env[hook.PrincipalEnv] != orchestratorName || s.Env[hook.OrchestratorRevisionEnv] != f.rev ||
		s.Env[hook.SettingsEnv] != f.orchestratorFile() || s.Permissions.DefaultMode != "auto" {
		t.Fatalf("AC1: a session started in the control checkout is not the orchestrator: %+v", s)
	}
	if !slices.Equal(s.AutoMode.Allow, f.policy().OrchestratorAllow()) {
		t.Fatalf("AC1: allow list: %v", s.AutoMode.Allow)
	}
}

func TestAC2OrchestrateAndASubAgentInTheControlCheckoutShareThePrincipalAndAllowList(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.cli("claude", fakeClaude)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	cmd, err := orchestrator(f.repo, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	s := f.controlSettings()
	for k, v := range s.Env {
		if !slices.Contains(cmd.Env, k+"="+v) {
			t.Errorf("AC2: satelle orchestrate does not start with %s=%s, which a sub-agent in the control checkout gets", k, v)
		}
	}
	if !slices.Contains(cmd.Env, hook.PrincipalEnv+"="+orchestratorName) {
		t.Fatalf("AC2: orchestrate env lacks the principal: %v", cmd.Env)
	}
}

func TestAC4PolicyApplyRewritesTheControlCheckoutsAllowList(t *testing.T) {
	f := newOrchFactory(t, claudeAgent)
	f.cli("claude", fakeClaude)
	if out, err := f.install(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	before := f.controlSettings()
	f.reapply(claudeAgent, "[orchestrator]\nallow = ['Run `make report`.']\n")
	var w bytes.Buffer
	regenerateHarness(f.repo, &w)
	after := f.controlSettings()
	if slices.Equal(before.AutoMode.Allow, after.AutoMode.Allow) || !slices.Equal(after.AutoMode.Allow, f.policy().OrchestratorAllow()) ||
		!strings.Contains(strings.Join(after.AutoMode.Allow, "\n"), "make report") || after.Env[hook.OrchestratorRevisionEnv] != f.rev {
		t.Fatalf("AC4: after apply the control checkout's allow list is not the new policy's:\n%v\n%s", after, w.String())
	}
}
