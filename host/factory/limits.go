package factory

import (
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func Stand(kept map[string]Lately, probes map[engine.Account]engine.Probe, holds func(cloud.Head) bool) map[string]cloud.Agent {
	all := map[string]cloud.Agent{}
	for name, n := range kept {
		if !n.Ended(probes[engine.Account{Agent: name, Program: n.Program, Model: n.Model}], holds) {
			all[name] = n.Agent
		}
	}
	return all
}

func (f *Factory) AbsentOf(agents map[string]Agent) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if _, err := f.Finds(agents[name].Program); err != nil {
			names = append(names, name)
		}
	}
	return names
}
