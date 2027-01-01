package factory

import (
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (n Lately) Ended(p engine.Probe, holds func(cloud.Head) bool) bool {
	return n.State == cloud.AtLimit && p.Ended != 0 && (n.Head.Sequence < p.Ended || !holds(n.Head))
}

func Stand(kept map[string]Lately, probes map[engine.Account]engine.Probe, holds func(cloud.Head) bool) map[string]cloud.Agent {
	all := map[string]cloud.Agent{}
	for name, n := range kept {
		if !n.Ended(probes[engine.Account{Agent: name, Program: n.Program, Model: n.Model}], holds) {
			all[name] = n.Agent
		}
	}
	return all
}

func (o Offer) HeardOf(name string) Lately {
	i := slices.IndexFunc(o.Heard, func(n Lately) bool { return n.Name == name })
	if i < 0 {
		return Lately{}
	}
	return o.Heard[i]
}

func (f *Factory) AbsentOf(agents map[string]Agent) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if _, err := f.Finds(agents[name].Program); err != nil {
			names = append(names, name)
		}
	}
	return names
}
