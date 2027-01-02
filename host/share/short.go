package share

import (
	"cmp"
	"context"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/placing"
)

func (f *Factory) KeptBack(h cloud.Host, a engine.Action) string {
	return cmp.Or(f.ShortFor(h, a), f.HeldFor(h, a))
}

func (f *Factory) shortages(c factory.Config, a engine.Action) (whys string) {
	if !f.Role.Many() {
		if why := f.KeptBack(cloud.Host{This: true}, a); why != "" {
			return "; " + why
		}
		return ""
	}
	ctx := context.Background()
	hosts, w := f.Role.Known(), f.WorkFor(ctx, c, nil, a)
	for _, h := range hosts {
		m := f.MachineFor(ctx, c, w, h, factory.Offer{}, false, nil)
		if h.Gone || placing.Says(w, m, placing.PrimeOnly, placing.Rests, placing.Role, placing.Bound).Why != "" {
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
