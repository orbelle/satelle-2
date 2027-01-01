package factory

import (
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type RanCommand struct {
	At  time.Time `json:"at"`
	Why string    `json:"why,omitempty"`
}

func CommandsOf(name string) string { return cloud.OfCommands + name }

func (f *Factory) NeedsCommands(agents map[string]Agent) (needs map[string]bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { needs = applied.RunsCommands() })
	for name, a := range agents {
		if a.Fallback != "" && needs[name] {
			needs[a.Fallback] = true
		}
	}
	return needs
}

func (f *Factory) CommandLacks(agents map[string]Agent) map[string]string {
	lacks := map[string]string{}
	kept, _ := f.Results()
	for name := range f.NeedsCommands(agents) {
		if a, last := agents[name], kept[name]; a.Is(last.Agent) && last.Ran != nil && last.Ran.Why != "" {
			lacks[CommandsOf(name)] = last.Ran.Why
		}
	}
	return lacks
}

func (f *Factory) commandLacksHere() map[string]string {
	f.Able.Mu.Lock()
	agents := f.Able.agents
	f.Able.Mu.Unlock()
	return f.CommandLacks(agents)
}
