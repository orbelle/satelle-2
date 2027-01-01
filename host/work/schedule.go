package work

import "github.com/orbelle/satelle/v2/engine"

func (f *Factory) RunOf(id string) *engine.Run {
	it, err := f.Item(id)
	if err != nil {
		return nil
	}
	return it.Run
}

func (f *Factory) MachineOfTask(id string) string {
	if run := f.RunOf(id); run != nil {
		return run.Machine
	}
	return ""
}
