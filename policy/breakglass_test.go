package policy

import (
	"strings"
	"testing"
)

func TestAC3BreakGlassMaxDurationIsReadFromPolicy(t *testing.T) {
	p, _, err := flowPolicy(t, "[breakglass]\nmax_duration = \"4h\"\n")
	if err != nil || p.BreakGlassMax() != "4h" {
		t.Fatalf("AC3: max_duration %q: %v", p.BreakGlassMax(), err)
	}
	p, _, err = flowPolicy(t, "")
	if err != nil || p.BreakGlassMax() != "" {
		t.Fatalf("AC3: undeclared max_duration %q: %v", p.BreakGlassMax(), err)
	}
	for _, bg := range []string{"[breakglass]\nmax_duration = \"soon\"\n", "[breakglass]\nmax_duration = \"-1h\"\n", "[breakglass]\nmax_duration = \"0s\"\n"} {
		if _, _, err := flowPolicy(t, bg); err == nil || !strings.Contains(err.Error(), "breakglass.max_duration") {
			t.Errorf("AC3: %q: %v", bg, err)
		}
	}
}
