package main

import (
	"os"
	"strings"
	"testing"
)

func TestAC4DoctorReportsWhetherTransitionsAreEnforced(t *testing.T) {
	runtime := t.TempDir()
	same := osAccount{UID: os.Getuid(), Name: "agents"}
	other := osAccount{UID: os.Getuid() + 1, Name: "satelle-agent"}
	for _, tc := range []struct {
		name, hub string
		sessions  osAccount
		want      string
		enforced  bool
	}{
		{"local hub, runtime owned by the sessions' user", "", same, notEnforced, false},
		{"local hub, sessions as a separate user", "", other, "a local file hub keeps the ledger", false},
		{"hub elsewhere, sessions as the credentials' user", "https://hub.example", same, "enforcement needs sessions run as a separate OS user", false},
		{"hub elsewhere, sessions as a separate user", "https://hub.example", other, "transitions enforced: the hub at https://hub.example", true},
	} {
		got := ledgerEnforcement(runtime, tc.hub, tc.sessions)
		if !strings.Contains(got, tc.want) {
			t.Errorf("AC4: %s: %q lacks %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, "transitions enforced") != tc.enforced || strings.Contains(got, "not enforced") == tc.enforced {
			t.Errorf("AC4: %s: enforced should be %v: %q", tc.name, tc.enforced, got)
		}
	}
}
