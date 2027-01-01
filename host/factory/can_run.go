package factory

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/staff"
)

type CanRun = query.CanRun

func HandsBack(c query.CanRun) bool {
	return len(c.Roles) != 0 && !slices.Contains(c.Roles, staff.Lead)
}

func (f *Factory) MachineOf(h cloud.Host) string {
	if h.This {
		return f.FullName()
	}
	return h.Machine
}

func (f *Factory) CanRun(h cloud.Host) (can query.CanRun) {
	f.Crew(false, func(c query.Crew) { can = c.CanRun(h) })
	return can
}
