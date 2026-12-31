package host

import (
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) leavesTo(a engine.Action, h cloud.Host) (why string) {
	if a.Kind == ofTalk {
		return ""
	}
	name := f.machineOf(h)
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
	if why != "" && h.This && f.staysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) overdue(a engine.Action, who string) (leaves bool) {
	h := f.hostOf(who, f.role.known())
	name := f.machineOf(h)
	f.Book.View(func(applied engine.Applied, _ engine.State) { _, leaves = applied.Leaves(name, a.Workflow) })
	return leaves && !(h.This && f.staysOnPrime(a))
}
