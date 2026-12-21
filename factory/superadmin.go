package factory

import (
	"encoding/json"
	"errors"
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

// SuperAdminRecorded reports whether the ledger records name's grant by the
// server's super-admin setting: a principal.add by SuperAdminActor marked
// super_admin, the one marker (sto_4226358e).
func (s *State) SuperAdminRecorded(name string) bool {
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Operation != "principal.add" || e.Subject != name || e.Actor != SuperAdminActor {
			continue
		}
		var marked struct {
			SuperAdmin bool `json:"super_admin"`
		}
		if json.Unmarshal([]byte(e.Evidence), &marked) == nil && marked.SuperAdmin {
			return true
		}
	}
	return false
}

// SuperAdminGranted reports whether name is a person holding role owner on
// this factory by the server's super-admin setting: only there is a super
// admin's account bound to it, and listed as one (sto_59ef3821).
func (f *Factory) SuperAdminGranted(name string) (bool, error) {
	s, err := f.Snapshot()
	if err != nil {
		return false, err
	}
	p, ok := s.Authority[name]
	return ok && p.Person && slices.Contains(p.Roles, OwnerRole) && s.SuperAdminRecorded(name), nil
}

// ErrAnotherPrincipal refuses to grant a super admin's role on a factory
// where a principal of that name is another's: trust never passes by name.
var ErrAnotherPrincipal = errors.New("a principal of that name is another's on this factory")

// GrantSuperAdminsWhere grants each of names role owner as
// GrantSuperAdmins does, on a factory other than the server's default
// (sto_59ef3821): a principal of that name already on the ledger is raised
// only when the setting granted it before or theirs reports it the
// admin's own (bound here to the admin's account); any other is left as it
// is and returned in refused.
func (f *Factory) GrantSuperAdminsWhere(names []string, theirs func(name string) bool) (granted, refused []string, err error) {
	err = f.update(func(s *State) error {
		granted, refused = nil, nil
		for _, name := range names {
			if _, held := s.Authority[name]; held && !s.SuperAdminRecorded(name) && (theirs == nil || !theirs(name)) {
				refused = append(refused, name)
				continue
			}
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
	return granted, refused, err
}
