package engine

import (
	"slices"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (a Applied) StaffOf(set *Set) staff.Staff {
	return staff.Staff{Roles: set.Roles, People: set.People, Members: a.Members, Out: a.Out, Maker: a.Maker}
}

func (a Applied) staff() staff.Staff { return a.StaffOf(a.set(a.Current)) }

func (a Applied) madeBy(maker string) Applied {
	if maker == "" {
		return a
	}
	a.Maker = maker
	if !a.Out[maker] && !slices.ContainsFunc(a.Members, func(m staff.Member) bool { return m.Name == maker }) {
		a.Members = append([]staff.Member{{Name: maker}}, a.Members...)
	}
	return a
}

func (b *Book) Member(op string, m staff.Membership, by Actor) error {
	return b.Note(op, "", m, by)
}

func (a Applied) Service(name string) bool {
	return slices.ContainsFunc(a.Members, func(m staff.Member) bool { return m.Service && m.Name == name })
}

func (f *folder) member(e ledger.Event) error {
	return with(e, func(v staff.Membership) {
		a := &f.applied
		at := func(name string) int {
			return slices.IndexFunc(a.Members, func(m staff.Member) bool { return m.Name == name })
		}
		*a = a.madeBy(v.Maker)
		i := at(v.Who)
		switch e.Operation {
		case staff.Joined, staff.Changed:
			delete(a.Out, v.Who)
			if i < 0 {
				a.Members = append(a.Members, staff.Member{Name: v.Who, Role: v.Role, Service: v.Service, Reader: v.Reader})
			} else {
				a.Members = slices.Clone(a.Members)
				a.Members[i].Role, a.Members[i].Service, a.Members[i].Reader = v.Role, v.Service, v.Reader
			}
		case staff.Left:
			a.Out[v.Who] = true
			if i >= 0 {
				a.Members = slices.Delete(slices.Clone(a.Members), i, i+1)
			}
		}
	})
}
