package host

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) knows(head cloud.Head) bool { return f.store.holds(head.Sequence, head.Hash) }

func (n lately) ended(p engine.Probe, holds func(cloud.Head) bool) bool {
	return n.State == cloud.AtLimit && p.Ended != 0 && (n.Head.Sequence < p.Ended || !holds(n.Head))
}

func stand(kept map[string]lately, probes map[engine.Account]engine.Probe, holds func(cloud.Head) bool) map[string]cloud.Agent {
	all := map[string]cloud.Agent{}
	for name, n := range kept {
		if !n.ended(probes[engine.Account{Agent: name, Program: n.Program, Model: n.Model}], holds) {
			all[name] = n.Agent
		}
	}
	return all
}

func (f *Factory) probe(name string, a Agent) (account engine.Account, limit engine.Limit, p engine.Probe) {
	account = engine.Account{Agent: name, Program: a.Program, Model: a.Model}
	f.Book.View(func(_ engine.Applied, state engine.State) { limit, p = state.Limits[account], state.Probes[account] })
	return account, limit, p
}

func (f *Factory) probes(name string, a Agent, now time.Time) bool {
	_, limit, p := f.probe(name, a)
	if p.Asked == 0 || p.ID != f.role.this() || !now.Before(limit.Until) {
		return false
	}
	if _, leads := f.role.may(); !leads && !f.role.current() {
		return false
	}
	kept, err := f.results()
	n := kept[name]
	return err == nil && !(a.is(n.Agent) && n.Head.Sequence >= p.Asked && f.knows(n.Head))
}

func (o offer) heardOf(name string) lately {
	i := slices.IndexFunc(o.Heard, func(n lately) bool { return n.Name == name })
	if i < 0 {
		return lately{}
	}
	return o.Heard[i]
}

func (f *Factory) limitedElsewhere(name string, a Agent, now time.Time) bool {
	var p *engine.Probe
	last, _ := f.Book.Head()
	holds := func(head cloud.Head) bool { return head.Sequence > last || f.knows(head) }
	return slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool {
		if h.This || h.Gone {
			return false
		}
		o, _ := offered(h)
		n := o.heardOf(name)
		if !a.is(n.Agent) || n.State != cloud.AtLimit || !n.Named || !now.Before(n.Until) {
			return false
		}
		if p == nil {
			_, _, found := f.probe(name, a)
			p = &found
		}
		return !n.ended(*p, holds)
	})
}

func (f *Factory) absentOf(agents map[string]Agent) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if _, err := f.finds(agents[name].Program); err != nil {
			names = append(names, name)
		}
	}
	return names
}

type hearing struct {
	host  cloud.Host
	offer offer
}

func (f *Factory) noteLimits(ctx context.Context, hosts []cloud.Host, now time.Time) error {
	if f.lacks(ctx) != nil {
		return nil
	}
	source, err := f.source()
	if err != nil {
		return err
	}
	agents, err := f.agentsAt(ctx, source)
	if err != nil {
		return err
	}
	var all []hearing
	for _, h := range hosts {
		if h.Gone && !h.This {
			continue
		}
		o, _ := f.offerOf(h)
		if h.This {
			kept, err := f.results()
			if err != nil {
				return err
			}
			o.Heard, o.Absent = slices.Collect(maps.Values(kept)), f.absentOf(agents)
		}
		all = append(all, hearing{h, o})
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if err := f.noteLimit(name, agents[name], all, now); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) noteLimit(name string, a Agent, all []hearing, now time.Time) error {
	account, limit, p := f.probe(name, a)
	stands := now.Before(limit.Until)
	on := func(at hearing) engine.AtMachine {
		return engine.AtMachine{Account: account, ID: at.host.ID, Host: recordedAs(at.host)}
	}
	said := func(at hearing) error {
		n := at.offer.heardOf(name)
		return f.Book.Note(engine.OpLimitSaid, "", engine.LimitSaid{AtMachine: on(at), Until: n.Until, Named: n.Named, Reason: n.Reason}, satelle)
	}
	from := p.SaidAt
	if p.AskedAt.After(from) {
		from = p.AskedAt
	}
	if !stands {
		from = time.Time{}
	}
	var latest *hearing
	for i, at := range all {
		n := at.offer.heardOf(name)
		if !a.is(n.Agent) {
			continue
		}
		if stands && p.Said != 0 && n.Answered && n.Head.Sequence >= p.Said && f.knows(n.Head) {
			return f.Book.Note(engine.OpLimitEnded, "", on(at), satelle)
		}
		if n.State != cloud.AtLimit || !now.Before(n.Until) || n.ended(p, f.knows) || !stands && !n.Named {
			continue
		}
		spot := spot{at.host.ID, name}
		if !stands && f.told.of[spot].State != cloud.AtLimit {
			continue
		}
		if told := f.told.at[spot]; !stands && told.After(from) {
			from = told
		}
		if latest == nil || n.Until.After(latest.offer.heardOf(name).Until) {
			latest = &all[i]
		}
	}
	if stands && latest != nil && latest.offer.heardOf(name).Until.After(limit.Until) {
		return said(*latest)
	}
	if stands && !limit.Named || !stands && latest == nil || now.Sub(from) < a.again() {
		return nil
	}
	asker, found := askerOf(name, a, p.ID, all)
	if !found {
		return nil
	}
	if !stands {
		if err := said(*latest); err != nil {
			return err
		}
	}
	return f.Book.Note(engine.OpLimitAsked, "", on(asker), satelle)
}

func askerOf(name string, a Agent, last int64, all []hearing) (asker hearing, found bool) {
	order := func(at hearing) int {
		rank := 0
		if !a.is(at.offer.heardOf(name).Agent) {
			rank = 2
		}
		if at.host.ID <= last {
			rank++
		}
		return rank
	}
	may := slices.DeleteFunc(slices.Clone(all), func(at hearing) bool {
		h, need := at.host, agentOf(name)
		return !h.This && !h.Serves || h.Cannot() != "" || h.TakesNone() || !slices.Contains(at.offer.Has, need) || at.offer.Lacks[need] != "" || slices.Contains(at.offer.Absent, name)
	})
	if len(may) == 0 {
		return hearing{}, false
	}
	return slices.MinFunc(may, func(x, y hearing) int {
		return cmp.Or(cmp.Compare(order(x), order(y)), cmp.Compare(x.host.ID, y.host.ID))
	}), true
}
