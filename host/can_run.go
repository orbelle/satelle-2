package host

import (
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

func (f *Factory) staysOnPrime(a engine.Action) bool {
	if a.Prime || a.Look != nil || f.applies(a) {
		return true
	}
	target, err := f.target(a.Item)
	return err == nil && target == ""
}

func (f *Factory) lacksRole(a engine.Action, h cloud.Host, prime bool) (why string) {
	f.crew(false, func(c query.Crew) { why = c.LacksRole(a, h) })
	if why != "" && prime && f.staysOnPrime(a) {
		return ""
	}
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
	if last, err := f.store.last(); err != nil || f.stock.Load() == nil && last < n.Head.Sequence {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	if err := f.HandBack(ctx); err != nil {
		return fmt.Errorf("the role is not handed back, and that is tried again: %w", err)
	}
	return nil
}
