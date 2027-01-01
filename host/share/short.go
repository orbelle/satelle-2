package share

import (
	"cmp"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) KeptBack(h cloud.Host, a engine.Action) string {
	return cmp.Or(f.ShortFor(h, a), f.HeldFor(h, a))
}

func (f *Factory) shortages(r engine.Running, a engine.Action) (whys string) {
	if !f.Role.Many() {
		if why := f.KeptBack(cloud.Host{This: true}, a); why != "" {
			return "; " + why
		}
		return ""
	}
	hosts := f.Role.Known()
	for _, h := range hosts {
		if h.Gone || a.Prime && !h.This || f.Rests(r, h, a) != "" || f.LacksRole(a, h, h.This) != "" || f.bound(a.Item, h.Worker()) != "" {
			continue
		}
		if why := f.KeptBack(h, a); why != "" {
			whys += "; " + cloud.Short(h.Worker(), hosts) + ": " + why
		}
	}
	return whys
}

func (f *Factory) WithoutShort(full []string) []string {
	hosts := f.Role.Known()
	return slices.DeleteFunc(slices.Clone(full), func(who string) bool { return f.OutOfSpace(f.HostOf(who, hosts)) })
}
