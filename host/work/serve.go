package work

import (
	"maps"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func Sessions(held map[string][]engine.Action, agent string) (n int) {
	for _, open := range held {
		for _, o := range open {
			if o.Agent == agent {
				n++
			}
		}
	}
	return n
}

func (f *Factory) BusyHere(c factory.Config) map[string][]engine.Action {
	held := f.Busy(c)[f.Me()]
	busy := map[string][]engine.Action{}
	maps.Copy(busy, held)
	f.Mu.Lock()
	defer f.Mu.Unlock()
	for id, runs := range f.Live {
		if runs > len(f.Quick[id]) {
			busy[id] = held[id]
		}
	}
	return busy
}
