package host

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func (f *Factory) self() cloud.Host { return thisOf(f.hosts()) }

func (f *Factory) hosts() []cloud.Host {
	hosts := f.role.known()
	if len(hosts) == 0 {
		if j, err := f.joined(); err == nil && j != nil {
			hosts = j.Hosts
		}
	}
	return hosts
}

func thisOf(hosts []cloud.Host) (h cloud.Host) {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This }); i >= 0 {
		h = hosts[i]
	}
	return h
}

func (f *Factory) barred(h cloud.Host, a engine.Action) string {
	if h.TakesNone() {
		return "it takes no work: it does " + h.DoesNow()
	}
	own, judged := false, ""
	f.Book.View(func(_ engine.Applied, state engine.State) {
		contributes := func(id string) bool {
			it := state.Items[id]
			return it != nil && it.Contributes(h.Principal)
		}
		if own = contributes(a.Item); own {
			judged = "this story"
		}
		for _, c := range a.Carries {
			if judged == "" && contributes(c.Item) {
				judged = c.Item
			}
		}
	})
	judges := a.Gate != "" || len(a.Criteria) != 0
	switch {
	case h.Does == staff.Own && !own:
		return fmt.Sprintf("it takes only steps of stories that %s contributes to", h.Whose())
	case judges && judged != "" && !h.OfManager():
		return fmt.Sprintf("%s contributes to %s and may not judge it", h.Whose(), judged)
	case len(a.Secrets) != 0 && !h.TakesAny():
		return "it does " + h.DoesNow() + ", and is given no secret of the factory"
	}
	return ""
}

const (
	storyNew    = "story new"
	storyRevise = "story revise"
	asksFor     = "request"
)

type loan struct {
	event   uint64
	checked bool
	host    int64
}

func loanOf(l cloud.Lease) loan { return loan{l.Event, l.Turn == checked, l.Host} }

func (f *Factory) barring(hosts []cloud.Host, who func(int64) string) func(cloud.Lease) string {
	why := map[loan]string{}
	for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
		for _, h := range hosts {
			l := loan{a.Event(), a.Kind == engine.KindCheck, h.ID}
			if said := f.barred(h, a); said != "" {
				why[l] = who(h.ID) + " may not go on with it: " + said
			} else if ended := cutOn(h, a); ended != "" {
				why[l] = ended
			}
		}
	}
	for _, it := range f.talkTurns() {
		for _, h := range hosts {
			if said := f.barred(h, query.TheAnswer(it, it.Talk.Turn.Agent)); said != "" {
				why[loan{it.Talk.Turn.ID, false, h.ID}] = who(h.ID) + " may not go on with it: " + said
			}
		}
	}
	return func(l cloud.Lease) string { return why[loanOf(l)] }
}

func mayOrder(hosts []cloud.Host, host int64, act string, items []string, contributes func(id, name string) bool) error {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == host })
	switch {
	case host == 0:
		return nil
	case i < 0:
		return engine.Refusal("the machine that asks is no longer a machine of this factory")
	case hosts[i].TakesNone():
		return engine.Refusal("the machine that asks changes nothing: it does " + hosts[i].DoesNow())
	case hosts[i].Does != staff.Own || act == storyNew || act == asksFor:
		return nil
	case len(items) == 0:
		return engine.Refusal(fmt.Sprintf("the machine that asks does %s, and %s is not given from there: only %s, %s and what changes nothing but stories that %s contributes to", hosts[i].DoesNow(), act, storyNew, asksFor, hosts[i].Whose()))
	}
	for _, id := range items {
		if !contributes(id, hosts[i].Principal) {
			return engine.Refusal(fmt.Sprintf("the machine that asks changes only stories that %s contributes to, and %s is none", hosts[i].Whose(), id))
		}
	}
	return nil
}

func (f *Factory) mayLead(hosts []cloud.Host, o cloud.Order) (err error) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == o.Host })
	if i < 0 || hosts[i].OfManager() || o.What == cloud.ActRequest || o.Story == nil {
		return nil
	}
	by := engine.Client(hosts[i].Whose(), hosts[i].Whose())
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if it := state.Items[o.About]; it != nil {
			err = applied.MayLead(by, it)
		}
		err = cmp.Or(err, applied.MayRaise(by, Story(*o.Story).created()))
	})
	return err
}

func (f *Factory) contributes(id, name string) bool {
	it, err := f.item(id)
	return err == nil && it.Contributes(name)
}
