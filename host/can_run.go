package host

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const CanRunAtStart = query.CanRunAtStart

type CanRun = query.CanRun

const heldBack = "no work is given out while the applied files have keys that are not read any more"

func handsBack(c query.CanRun) bool {
	return len(c.Roles) != 0 && !slices.Contains(c.Roles, staff.Lead)
}

func (f *Factory) replaced(ctx context.Context, c Config) string {
	if known, ok := f.gone.Load(c.source); ok {
		return known.(string)
	}
	dir, err := f.substrate(ctx, c.source)
	if err != nil {
		return ""
	}
	_, err = engine.Load(filepath.Join(dir, "workflows"))
	gone := goneIn(c, err)
	if err == nil || gone != "" {
		f.gone.Store(c.source, gone)
	}
	return gone
}

func (f *Factory) machineOf(h cloud.Host) string {
	if h.This {
		return f.fullName()
	}
	return h.Machine
}

func (f *Factory) canRun(h cloud.Host) (can query.CanRun) {
	f.crew(false, func(c query.Crew) { can = c.CanRun(h) })
	return can
}

func (f *Factory) callsAgents(h cloud.Host) (calls bool) {
	f.crew(false, func(c query.Crew) { calls = c.Applied.CallsAgents(c.CanRun(h).Roles) })
	return calls
}

func (f *Factory) mayLeadHere() bool {
	hosts := f.hosts()
	if prime, _ := cloud.PrimeOf(hosts); prime.This || !f.role.many() && len(hosts) < 2 {
		return true
	}
	return thisOf(hosts).Leads() && !handsBack(f.canRun(cloud.Host{This: true}))
}

func (f *Factory) pushesAt(repository, version string) (pushes bool) {
	f.crew(false, func(c query.Crew) {
		pushes = c.Applied.Pushes(cmp.Or(version, c.Applied.Current), c.CanRun(cloud.Host{This: true}).Roles, repository)
	})
	return pushes
}

func (f *Factory) needsPush(repository string) bool {
	return f.mayLeadHere() || f.pushesAt(repository, "")
}

func (f *Factory) pushedBefore(repository string) bool {
	older := map[string]string{}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for _, id := range state.Live {
			if it := state.Items[id]; it.Begun() && it.Version != applied.Current {
				older[id] = it.Version
			}
		}
	})
	for id, version := range older {
		if name, err := f.target(id); err == nil && name == repository && f.pushesAt(repository, version) {
			return true
		}
	}
	return false
}

func (f *Factory) workPushes(a engine.Action) (is bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { is = applied.WorkPushes(a) })
	return is
}

func (f *Factory) onlyReads(a engine.Action) (is bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { is = applied.OnlyReads(a) })
	return is
}

func (f *Factory) agentsHere(ctx context.Context, commit string) (map[string]Agent, error) {
	agents, err := f.agentsAt(ctx, commit)
	if err != nil || f.callsAgents(cloud.Host{This: true}) {
		return agents, err
	}
	return map[string]Agent{}, nil
}

func (f *Factory) withoutAgents(a engine.Action, h cloud.Host) string {
	if a.Agent == "" || f.callsAgents(h) {
		return ""
	}
	return "its roles have no work of an agent, so its agents are not checked"
}

func (f *Factory) hostOf(who string, hosts []cloud.Host) cloud.Host {
	return query.HostOf(who, f.me(), hosts)
}

func (f *Factory) withoutCommits(a engine.Action) bool {
	target, err := f.target(a.Item)
	return a.Kind == ofTalk || err == nil && target == ""
}

func (f *Factory) byRole(a engine.Action) (is bool) {
	bare := f.withoutCommits(a)
	f.crew(false, func(c query.Crew) { is = c.ByRole(a, bare) })
	return is
}

func (f *Factory) staysOnPrime(a engine.Action) (stays bool) {
	bare := f.withoutCommits(a)
	f.crew(false, func(c query.Crew) { stays = c.StaysOnPrime(a, bare) })
	return stays
}

func (f *Factory) lacksRole(a engine.Action, h cloud.Host, prime bool) (why string) {
	bare := f.withoutCommits(a)
	f.crew(false, func(c query.Crew) {
		if why = c.LacksRole(a, h, bare); why != "" && prime && c.StaysOnPrime(a, bare) {
			why = ""
		}
	})
	return why
}

func (f *Factory) runsSchedule(schedule, who string) (may bool) {
	h := f.hostOf(who, f.role.known())
	f.crew(false, func(c query.Crew) { may = c.LacksRoleOf(schedule, h) == "" })
	return may
}

func (f *Factory) yieldsRole(ctx context.Context, n cloud.Naming) error {
	me := thisOf(n.Hosts)
	if !me.Leads() || me.HandedBack || !handsBack(f.canRun(me)) {
		return nil
	}
	if last, err := f.store.last(); err != nil || last < n.Head.Sequence {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	if err := f.HandBack(ctx); err != nil {
		return fmt.Errorf("the role is not handed back, and that is tried again: %w", err)
	}
	return nil
}
