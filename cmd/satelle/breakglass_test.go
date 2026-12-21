package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3SatelleBreakglassOpenIsRefusedInAnAgentSession(t *testing.T) {
	for _, marker := range agentSessionMarkers {
		t.Setenv(marker, "")
	}
	t.Setenv("CLAUDECODE", "1")
	for _, args := range [][]string{{"open", "--why", "sev-1", "--for", "1h"}, {"close"}} {
		err := breakGlassCommand(args, globals{dir: t.TempDir()})
		if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "person's act") || !strings.Contains(err.Error(), "role owner") || !strings.Contains(err.Error(), "CLAUDECODE") {
			t.Fatalf("AC3: %v in an agent session: %v", args, err)
		}
	}
}

func TestAC3SatelleBreakglassOpenNeedsAReasonAndADuration(t *testing.T) {
	for _, args := range [][]string{{"open", "--for", "1h"}, {"open", "--why", "sev-1"}, {"open", "--why", " ", "--for", "1h"}} {
		if err := breakGlassCommand(args, globals{dir: t.TempDir()}); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "--why REASON and --for DURATION are required") {
			t.Fatalf("AC3: %v: %v", args, err)
		}
	}
}

func remoteState(mode string, primary string, now time.Time) *factory.State {
	return &factory.State{
		Policy:      &factory.AppliedPolicy{Name: "satelle-2-factory", Mode: mode},
		DriverLease: &factory.DriverLease{Epoch: 3, Holder: "driver", Host: primary, Until: now.Add(time.Minute).UnixMilli()},
	}
}

func TestAC1ANonPrimaryRemoteRefusesToDriveInObserveModeNamingEnforceAsTheRepair(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	err := remoteModeRefused(remoteState("observe", "nuc", now), t.TempDir(), "remote-1", now)
	if !errors.Is(err, errRefused) {
		t.Fatalf("AC1: a non-primary remote in observe mode drives: %v", err)
	}
	for _, want := range []string{"refuses to drive on remote-1", "factory satelle-2-factory", "primary is nuc", "observe mode", "repair: run the factory in enforce mode", `mode = "enforce"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC1: the refusal lacks %q: %v", want, err)
		}
	}
	if err := remoteModeRefused(remoteState("", "nuc", now), t.TempDir(), "remote-1", now); !errors.Is(err, errRefused) {
		t.Fatalf("AC1: a policy with no mode is observe: %v", err)
	}
	if err := remoteModeRefused(remoteState("enforce", "nuc", now), t.TempDir(), "remote-1", now); err != nil {
		t.Fatalf("AC1: an enforce-mode remote is refused: %v", err)
	}
	if err := remoteModeRefused(remoteState("observe", "remote-1", now), t.TempDir(), "remote-1", now); err != nil {
		t.Fatalf("AC1: the primary itself is refused: %v", err)
	}
	if err := remoteModeRefused(remoteState("observe", "nuc", now.Add(-2*time.Minute)), t.TempDir(), "remote-1", now); err != nil {
		t.Fatalf("AC1: a remote with no live primary, which becomes the primary, is refused: %v", err)
	}
}

func TestAC1ANonPrimaryRemoteRefusesWhileAnyDeclaredHarnessHookRunsInObserveMode(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s := remoteState("enforce", "nuc", now)
	s.Policy.Hooks = map[string]kernel.Hook{"pi": {Mode: kernel.Enforce}, "grok": {Mode: kernel.Observe}}
	err := remoteModeRefused(s, t.TempDir(), "remote-1", now)
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "[hooks.grok] observe mode") || strings.Contains(err.Error(), "[hooks.pi]") || !strings.Contains(err.Error(), "repair: run the factory in enforce mode") {
		t.Fatalf("AC1: a remote whose grok hooks observe: %v", err)
	}
	s.Policy.Hooks["grok"] = kernel.Hook{}
	if err := remoteModeRefused(s, t.TempDir(), "remote-1", now); err != nil {
		t.Fatalf("AC1: every declared harness enforces: %v", err)
	}
}
