package help

import (
	"os"
	"strings"
	"testing"
)

// AC12 (story 13): satelle help release documents the install contract
// (build the landed sha, run the staged binary's serve --self-test, refuse
// while an attempt is pending, place the guard script, rename into place
// keeping satelle.prev) and settle = "upgrade"; help workflows and commands
// document the guarded reload, --self-test and what doctor reports; and
// docs/RUN.md documents the user unit (Restart=always, WatchdogSec,
// ExecStartPre running the guard) and the best-effort warning without it.
func TestHelpDocumentsTheInstallContractAndTheUserUnit_AC12(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for topic, wants := range map[string][]string{
		"release": {"INSTALL CONTRACT", "SETTLE ON THE UPGRADE", `settle = "upgrade"`, "build the landed sha",
			"serve --self-test", "refuse while an attempt is pending", "place the guard script", "satelle-upgrade-guard",
			"keep the running binary as satelle.prev", "rename the staged one into place", "driver.upgraded", "driver.rolled-back",
			"fault with cause upgrade", "infrastructure bound (6h)", "SATELLE_CONTROL", "SATELLE_DRIVER_BIN", "exits 75",
			"warns at reload that rollback is best effort"},
		"workflows": {"driver-upgrade.json", "[driver] health", "three sweeps that reach the hub", "status 75", "WatchdogSec",
			`settle = "upgrade" while [driver] reload lacks "binary"`, "health that is not a positive duration"},
		"commands": {"satelle serve --self-test", "dry sweep", "/v1 protocol", "unsettled upgrade attempt", "best effort"},
	} {
		body, ok := Lookup(topic)
		if !ok {
			t.Fatalf("no topic %s", topic)
		}
		for _, want := range wants {
			if !strings.Contains(flat(body.Body), flat(want)) {
				t.Errorf("satelle help %s lacks %q", topic, want)
			}
		}
	}
	run, err := os.ReadFile("../docs/RUN.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Restart=always", "WatchdogSec=", "NotifyAccess=main", "ExecStartPre=-/bin/sh <the executable's directory>/satelle-upgrade-guard start",
		"ExecStopPost=-/bin/sh <the executable's directory>/satelle-upgrade-guard stopped", "Type=notify", "READY=1",
		"satelle service install --bin ~/.local/bin/satelle", "WATCHDOG=1", "warns at reload that rollback is best effort",
		"and `satelle doctor` reports it"} {
		if !strings.Contains(flat(string(run)), flat(want)) {
			t.Errorf("docs/RUN.md lacks %q", want)
		}
	}
}
