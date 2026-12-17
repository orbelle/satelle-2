package kernel

import (
	"testing"
	"time"
)

// AC2 (story 13): settle = "upgrade" validates on a post-land run station
// while [driver] reload lists "binary"; an unknown settle value is an
// error, and so is settle = "upgrade" while reload lacks "binary" or on a
// station that is not a post-land run station.
func TestValidateStationSettle_AC2(t *testing.T) {
	install := Station{Action: "run", Command: "rebuild", Settle: SettleUpgrade, Rounds: 2, Next: "done"}
	ok := postLandProcess(map[string]Station{"rebuild": install})
	ok.Driver = Driver{Reload: []string{ReloadBinary}}
	if errs := ok.Diagnose(nil).Errors(); len(errs) > 0 {
		t.Fatalf("a settle = upgrade station with reload binary failed validation: %v", errs)
	}
	noReload := postLandProcess(map[string]Station{"rebuild": install})
	noReload.Driver = Driver{Reload: []string{ReloadPolicy}}
	requireDiagnostics(t, noReload.Diagnose(nil).Errors(), `stations["rebuild"].settle`, `while [driver] reload lacks "binary"`)

	unknown := install
	unknown.Settle = "deploy"
	p := postLandProcess(map[string]Station{"rebuild": unknown})
	p.Driver = Driver{Reload: []string{ReloadBinary}}
	requireDiagnostics(t, p.Diagnose(nil).Errors(), `unknown settle "deploy"`)

	p = postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"},
		"release": {Action: "land", Command: "land", Settle: SettleUpgrade, Next: "rebuild"}})
	p.Driver = Driver{Reload: []string{ReloadBinary}}
	requireDiagnostics(t, p.Diagnose(nil).Errors(), `settle at station "release", whose action is "land", not run`)
}

// AC11 (story 13): a [driver] health that is not a positive duration is a
// validate error; a valid one is the health window, unset the default 2m.
func TestValidateDriverHealth_AC11(t *testing.T) {
	for _, bad := range []string{"two minutes", "5", "-1m", "0s"} {
		p := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
		p.Driver = Driver{Reload: []string{ReloadBinary}, Health: bad}
		requireDiagnostics(t, p.Diagnose(nil).Errors(), "driver.health", `health "`+bad+`" is not a positive duration`)
	}
	p := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
	p.Driver = Driver{Reload: []string{ReloadBinary}, Health: "90s"}
	if errs := p.Diagnose(nil).Errors(); len(errs) > 0 {
		t.Fatalf("health 90s failed validation: %v", errs)
	}
	if got := p.Driver.HealthWindow(); got != 90*time.Second {
		t.Fatalf("health window %s, want 90s", got)
	}
	if got := (Driver{}).HealthWindow(); got != 2*time.Minute || DefaultHealth != 2*time.Minute {
		t.Fatalf("default health window %s, want 2m", got)
	}
}
