package factory

import (
	"errors"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// Review S1 (sto_59ef3821 AC3): EnsureOwner raises a super admin's
// principal only where it is the admin's: new to the ledger, registered by
// the super-admin settings before, or claimed (bound to the admin's own
// account). A principal of that name that is another's is refused with
// ErrAnotherPrincipal and left as it is; trust never passes by name.
func TestReviewS1EnsureOwnerOnlyRaisesTheAdminsOwn(t *testing.T) {
	f := ownedLedger(t)
	satelleAdds := func(name string) int {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range s.Events {
			if e.Operation == "principal.add" && e.Subject == name && e.Actor == "satelle" {
				n++
			}
		}
		return n
	}
	roles := func(name string) []string {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s.Authority[name].Roles
	}

	// New to the ledger: raised, and listed as the super admin.
	if added, err := f.EnsureOwner("ada", false); err != nil || !added {
		t.Fatalf("S1: a new principal: added %v, %v", added, err)
	}
	if ok, err := f.SuperAdmin("ada"); !ok || err != nil || !slices.Contains(roles("ada"), "owner") {
		t.Errorf("S1: the new principal is not the listed super admin with role owner: %v %v %v", ok, err, roles("ada"))
	}
	// Registered by the settings before: nothing more is recorded.
	if added, err := f.EnsureOwner("ada", false); err != nil || added || satelleAdds("ada") != 1 {
		t.Errorf("S1: a second start: added %v, %v, %d events", added, err, satelleAdds("ada"))
	}

	// Another's of that name: refused and left as it is.
	if err := f.AddPrincipal("bob", "eve", kernel.Principal{Person: true, Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	added, err := f.EnsureOwner("eve", false)
	if added || !errors.Is(err, ErrAnotherPrincipal) {
		t.Errorf("S1: another's principal: added %v, %v, want ErrAnotherPrincipal", added, err)
	}
	if r := roles("eve"); !slices.Equal(r, []string{"reviewer"}) || satelleAdds("eve") != 0 {
		t.Errorf("S1: another's principal was changed: roles %v, %d events", r, satelleAdds("eve"))
	}
	if ok, _ := f.SuperAdmin("eve"); ok {
		t.Error("S1: another's principal is listed as the super admin")
	}
	// An owner of that name is still another's: not adopted silently.
	if _, err := f.EnsureOwner("bob", false); !errors.Is(err, ErrAnotherPrincipal) {
		t.Errorf("S1: the ledger's own owner named as a super admin: %v, want ErrAnotherPrincipal", err)
	}
	if ok, _ := f.SuperAdmin("bob"); ok || satelleAdds("bob") != 0 {
		t.Error("S1: the ledger's own owner was registered as the super admin")
	}

	// Claimed (bound to the admin's own account): raised, roles kept.
	if added, err := f.EnsureOwner("eve", true); err != nil || !added {
		t.Fatalf("S1: a claimed principal: added %v, %v", added, err)
	}
	if r := roles("eve"); !slices.Contains(r, "owner") || !slices.Contains(r, "reviewer") || satelleAdds("eve") != 1 {
		t.Errorf("S1: the claimed principal: roles %v, %d events", r, satelleAdds("eve"))
	}
	if ok, _ := f.SuperAdmin("eve"); !ok {
		t.Error("S1: the claimed principal is not listed as the super admin")
	}
}
