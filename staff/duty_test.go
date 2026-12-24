package staff_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/staff"
)

func TestAMachineDoesNoMoreThanTheRightsOfItsPersonAllow(t *testing.T) {
	t.Parallel()
	s := crew()
	s.Roles["helper"] = []string{staff.Contribute}
	s.Roles["guest"] = []string{staff.See}
	s.Members = []staff.Member{{Name: "ann", Role: "admin"}, {Name: "bo", Role: "developer"}, {Name: "cy", Role: "helper"}, {Name: "di", Role: "guest"}, {Name: "ed", Role: "user"}}
	chosen := []string{"", staff.Lead, staff.Work, staff.Own, staff.Watch}
	for name, does := range map[string][]string{
		"ann": {staff.Lead, staff.Lead, staff.Work, staff.Own, staff.Watch},
		"bo":  {staff.Work, staff.Work, staff.Work, staff.Own, staff.Watch},
		"cy":  {staff.Own, staff.Own, staff.Own, staff.Own, staff.Watch},
		"di":  {staff.Watch, staff.Watch, staff.Watch, staff.Watch, staff.Watch},
		"ed":  {staff.Nothing, staff.Nothing, staff.Nothing, staff.Nothing, staff.Nothing},
		"who": {staff.Nothing, staff.Nothing, staff.Nothing, staff.Nothing, staff.Nothing},
	} {
		for i, want := range does {
			if got := staff.Fits(chosen[i], s.Rights(name)); got != want {
				t.Errorf("a machine of %s that is to do %q does %s, and not %s", name, chosen[i], got, want)
			}
		}
	}
}
