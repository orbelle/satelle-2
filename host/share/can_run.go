package share

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const CanRunAtStart = query.CanRunAtStart

const HeldBack = "no work is given out while the applied files have keys that are not read any more"

func (f *Factory) Replaced(ctx context.Context, c factory.Config) string {
	if known, ok := f.gone.Load(c.Source); ok {
		return known.(string)
	}
	dir, err := f.Substrate(ctx, c.Source)
	if err != nil {
		return ""
	}
	_, err = engine.Load(filepath.Join(dir, "workflows"))
	gone := factory.GoneIn(c, err)
	if err == nil || gone != "" {
		f.gone.Store(c.Source, gone)
	}
	return gone
}

func (f *Factory) withoutAgents(a engine.Action, h cloud.Host) string {
	if a.Agent == "" || f.CallsAgents(h) {
		return ""
	}
	return "its roles have no work of an agent, so its agents are not checked"
}

func (f *Factory) LacksRole(a engine.Action, h cloud.Host, prime bool) (why string) {
	f.Crew(false, func(c query.Crew) { why = c.LacksRole(a, h) })
	if why != "" && prime && f.StaysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) RunsSchedule(schedule, who string) (may bool) {
	h := f.HostOf(who, f.Role.Known())
	f.Crew(false, func(c query.Crew) { may = c.LacksRoleOf(schedule, h) == "" })
	return may
}

func (f *Factory) YieldsRole(ctx context.Context, n cloud.Naming) error {
	me := factory.ThisOf(n.Hosts)
	if !me.Leads() || me.HandedBack || !factory.HandsBack(f.CanRun(me)) {
		return nil
	}
	if last, err := f.Store.Last(); err != nil || last < n.Head.Sequence {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, factory.Answering)
	defer cancel()
	if err := f.HandBack(ctx); err != nil {
		return fmt.Errorf("the role is not handed back, and that is tried again: %w", err)
	}
	return nil
}
