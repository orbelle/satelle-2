package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1OpenDaysAndOverLimitRolesAreReadFromFlow(t *testing.T) {
	p, _, err := flowPolicy(t, "[flow]\nopen_limit = 10\nopen_days = 3\nover_limit_roles = ['owner', 'release']\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.OpenLimit() != 10 || p.OpenDays() != 3 || !slices.Equal(p.OverLimitRoles(), []string{"owner", "release"}) {
		t.Fatalf("AC1: open_limit %d open_days %d over_limit_roles %v", p.OpenLimit(), p.OpenDays(), p.OverLimitRoles())
	}
	p, _, err = flowPolicy(t, "[flow]\nopen_limit = 10\n")
	if err != nil || p.OpenDays() != 0 || p.OverLimitRoles() != nil {
		t.Fatalf("AC1: undeclared open_days %d and over_limit_roles %v: %v", p.OpenDays(), p.OverLimitRoles(), err)
	}
	if !slices.Equal(kernel.DefaultOverLimitRoles, []string{"owner", "operator"}) {
		t.Fatalf("AC3: the default over-limit roles are %v", kernel.DefaultOverLimitRoles)
	}
}

func TestAC1OpenDaysInvalidNamesKey(t *testing.T) {
	for _, flow := range []string{
		"[flow]\nopen_limit = 5\nopen_days = 0\n",
		"[flow]\nopen_limit = 5\nopen_days = -2\n",
		"[flow]\nopen_limit = 5\nopen_days = 1.5\n",
		"[flow]\nopen_days = 3\n",
		"[flow]\nopen_limit = 5\nover_limit_roles = ['']\n",
	} {
		_, _, err := flowPolicy(t, flow)
		if err == nil || !strings.Contains(err.Error(), "open_days") && !strings.Contains(err.Error(), "over_limit_roles") {
			t.Errorf("AC1: %q: %v", flow, err)
		}
	}
}
