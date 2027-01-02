package host

import (
	"cmp"
	"context"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/host/share"
)

func (f *Factory) fromFiles(ctx context.Context, c factory.Config, lacks error, serving bool, a engine.Action) (placing.Work, func() []placing.Machine) {
	w, o := f.WorkFor(ctx, c, nil, a), factory.Offer{Lacks: map[string]string{}}
	ofWork := w.Knows
	w.Knows = func(r placing.Rule, a engine.Action) (k placing.Answer) {
		switch r {
		case placing.Lacks:
			k.Why = share.SaysOf(lacks)
			return k
		case placing.Words:
			if serving {
				k.Why = f.Unoffered(a, f.OwnWords(), true).Why
			}
			return k
		case placing.Overran, placing.Files:
			return k
		}
		return ofWork(r, a)
	}
	if serving {
		o.Check = cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns})
		for _, l := range f.Lacking() {
			o.Lacks[l.What] = l.Why
		}
	}
	m := f.Single(ctx, c, w, o, serving)
	knows, needs := m.Knows, m.Needs
	m.Needs = func(a engine.Action) (n placing.Needed) {
		if serving {
			n = needs(a)
			n.Said = nil
		}
		return n
	}
	m.Knows = func(r placing.Rule, a engine.Action) placing.Answer {
		if r == placing.PassedOver {
			return placing.Answer{}
		}
		return knows(r, a)
	}
	return w, func() []placing.Machine { return []placing.Machine{m} }
}
