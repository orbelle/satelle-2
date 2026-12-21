package factory

import (
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const SuperAdminActor = "satelle"

func superAdminGrant(a kernel.Authority, name string) (kernel.Principal, bool, error) {
	if !principalShape.MatchString(name) || slices.Contains(ReservedActors, name) {
		return kernel.Principal{}, false, fmt.Errorf("super admin %q is not a principal name", name)
	}
	p, held := a[name]
	switch {
	case held && !p.Person:
		return kernel.Principal{}, false, fmt.Errorf("super admin %q is an agent principal on the ledger; a super admin is a person", name)
	case held && slices.Contains(p.Roles, OwnerRole):
		return p, false, nil
	}
	p.Person, p.Roles = true, append(slices.Clone(p.Roles), OwnerRole)
	slices.Sort(p.Roles)
	return p, true, nil
}

func (f *Factory) GrantSuperAdmins(names []string) ([]string, error) {
	var granted []string
	err := f.update(func(s *State) error {
		granted = nil
		for _, name := range names {
			p, grant, err := superAdminGrant(s.Authority, name)
			if err != nil {
				return err
			}
			if !grant {
				continue
			}
			_, replaced := s.Authority[name]
			if s.Authority == nil {
				s.Authority = kernel.Authority{}
			}
			s.Authority[name] = p
			s.recordAs(SuperAdminActor, ledger.KindSatelle, "principal.add", name, "", mustJSON(map[string]any{
				"kind": ledger.KindPerson, "roles": p.Roles, "super_admin": true, "replaced": replaced}))
			granted = append(granted, name)
		}
		return nil
	})
	return granted, err
}
