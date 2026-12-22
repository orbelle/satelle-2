package help

import (
	"strings"
	"testing"
)

func TestHelpDocumentsTheInstallContract_AC12(t *testing.T) {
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
}
