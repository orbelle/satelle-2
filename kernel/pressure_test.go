package kernel

import "testing"

func TestAC3ThePolicysPressureLimitIsAPercentage(t *testing.T) {
	for limit, bad := range map[float64]bool{-1: true, 0: false, 30: false, 100: false, 100.5: true} {
		p := Process{}
		p.Name = "x"
		p.Driver.PressureLimit = limit
		found := false
		for _, d := range p.Diagnose(Authority{}) {
			if d.Severity == SeverityError && d.Location == "driver.pressure_limit" {
				found = true
			}
		}
		if found != bad {
			t.Errorf("AC3: pressure_limit %g: error %v, want %v", limit, found, bad)
		}
	}
}
