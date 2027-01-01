package work

import (
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	StoryNew = "story new"
	asksFor  = "request"
)

func MayOrder(hosts []cloud.Host, host int64, act string, items []string, contributes func(id, name string) bool) error {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == host })
	switch {
	case host == 0:
		return nil
	case i < 0:
		return engine.Refusal("the machine that asks is no longer a machine of this factory")
	case hosts[i].TakesNone():
		return engine.Refusal("the machine that asks changes nothing: it does " + hosts[i].DoesNow())
	case hosts[i].Does != staff.Own || act == StoryNew || act == asksFor:
		return nil
	case len(items) == 0:
		return engine.Refusal(fmt.Sprintf("the machine that asks does %s, and %s is not given from there: only %s, %s and what changes nothing but stories that %s contributes to", hosts[i].DoesNow(), act, StoryNew, asksFor, hosts[i].Whose()))
	}
	for _, id := range items {
		if !contributes(id, hosts[i].Principal) {
			return engine.Refusal(fmt.Sprintf("the machine that asks changes only stories that %s contributes to, and %s is none", hosts[i].Whose(), id))
		}
	}
	return nil
}

func (f *Factory) Contributes(id, name string) bool {
	it, err := f.Item(id)
	return err == nil && it.Contributes(name)
}
