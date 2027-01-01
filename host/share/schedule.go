package share

import (
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) Scheduling() func() (serving, kept []string, known bool) {
	served := map[int64]time.Time{}
	return func() (serving, kept []string, known bool) {
		j, err := f.Membership()
		if err != nil {
			return nil, nil, false
		}
		if j == nil {
			return []string{f.Me()}, []string{f.Me()}, true
		}
		hosts, now, grace := f.Role.Known(), f.Role.Heard(), f.workGrace()
		for _, h := range hosts {
			if !h.TakesAny() {
				continue
			}
			if h.This || h.Serves {
				serving, served[h.ID] = append(serving, h.Worker()), now
			} else if served[h.ID].IsZero() {
				served[h.ID] = h.Seen
			}
			if now.Sub(served[h.ID]) <= grace {
				kept = append(kept, h.Worker())
			}
		}
		return serving, kept, !now.IsZero()
	}
}

func (f *Factory) unknownRun(id string) string {
	run := f.RunOf(id)
	if run == nil {
		return ""
	}
	j, err := f.Membership()
	if err != nil {
		return err.Error()
	}
	if j != nil && j.Sent < run.Event {
		return fmt.Sprintf("the server does not hold yet that %s was made, and another machine could make it too", id)
	}
	return ""
}

func (f *Factory) bound(id, who string) string {
	of := f.MachineOfTask(id)
	if of == "" || of == who {
		return ""
	}
	return "it is the task of " + f.nameOf(of)
}

func (f *Factory) recalled(worker string) string {
	f.Book.View(func(_ engine.Applied, state engine.State) { worker = state.Named(worker) })
	return worker
}

func (f *Factory) nameOf(worker string) string {
	return cloud.Short(f.recalled(worker), f.Role.Known())
}

func OfThis(rows []engine.Scheduled, me string) []engine.Scheduled {
	return slices.DeleteFunc(rows, func(r engine.Scheduled) bool { return r.On == engine.OnMachine && r.Machine != me })
}
