package work

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) CallsAgents(h cloud.Host) (calls bool) {
	f.Crew(false, func(c query.Crew) { calls = c.Applied.CallsAgents(c.CanRun(h).Roles) })
	return calls
}

func (f *Factory) AgentsHere(ctx context.Context, commit string) (map[string]factory.Agent, error) {
	agents, err := f.AgentsAt(ctx, commit)
	if err != nil || f.CallsAgents(cloud.Host{This: true}) {
		return agents, err
	}
	return map[string]factory.Agent{}, nil
}

func (f *Factory) HostOf(who string, hosts []cloud.Host) cloud.Host {
	return query.HostOf(who, f.Me(), hosts)
}

func (f *Factory) StaysOnPrime(a engine.Action) bool {
	if a.Prime || a.Look != nil || f.Applies(a) {
		return true
	}
	target, err := f.Target(a.Item)
	return err == nil && target == ""
}
