package share

import (
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) LeavesTo(a engine.Action, h cloud.Host) (why string) {
	name := f.MachineOf(h)
	f.Book.View(func(applied engine.Applied, state engine.State) {
		long, leaves := applied.Leaves(name, a.Workflow)
		it := state.Items[a.Item]
		if !leaves || it != nil && it.Overdue {
			return
		}
		if it == nil || it.LeftSince.IsZero() {
			why = fmt.Sprintf("it leaves workflow %s to other machines for %s, counted from when its work is ready and no machine works on it", a.Workflow, long)
		} else if until := it.LeftSince.Add(time.Duration(long)); time.Now().Before(until) {
			why = fmt.Sprintf("it leaves workflow %s to other machines until %s", a.Workflow, until.UTC().Format(time.RFC3339))
		}
	})
	if why != "" && h.This && f.StaysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) Overdue(a engine.Action, who string) (leaves bool) {
	h := f.HostOf(who, f.Role.Known())
	name := f.MachineOf(h)
	f.Book.View(func(applied engine.Applied, _ engine.State) { _, leaves = applied.Leaves(name, a.Workflow) })
	return leaves && !(h.This && f.StaysOnPrime(a))
}
