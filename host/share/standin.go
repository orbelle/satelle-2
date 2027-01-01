package share

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

func (f *Factory) doneBy(ctx context.Context, o factory.Offer, a engine.Action) (name, why string, is factory.Refusing) {
	need := f.NeedOf(ctx, a.Item, a.Agent)
	if o.Lacks[need] == "" {
		if need = f.CommandNeed(ctx, a); o.Lacks[need] == "" {
			return a.Agent, "", perhaps
		}
	}
	agent, err := f.Agent(ctx, a.Item, a.Agent)
	why, _ = o.HasNot([]string{need})
	if err != nil || agent.Fallback == "" {
		return "", why, Wanting
	}
	other, err := f.Agent(ctx, a.Item, agent.Fallback)
	if err != nil {
		return "", err.Error(), perhaps
	}
	if a.OtherFamily && slices.Contains(a.Families, other.Family) {
		return "", fmt.Sprintf("%s, and its fallback %s is of the family %s, which did the work", why, agent.Fallback, other.Family), Wanting
	}
	instead := a
	instead.Agent = agent.Fallback
	needs := append([]string{f.NeedOf(ctx, a.Item, agent.Fallback)}, o.MissingOf([]string{f.CommandNeed(ctx, instead)})...)
	if also, surely := o.HasNot(needs); surely {
		return "", why + ", and its fallback does not take over: " + also, Wanting
	} else if also != "" {
		return "", why + ", and its fallback does not take over: " + also, perhaps
	}
	if limit, reached := f.Limit(agent.Fallback, other); reached {
		return "", fmt.Sprintf("%s, and its fallback %s is at its limit until %s", why, agent.Fallback, limit.Until.Local().Format(time.RFC3339)), perhaps
	}
	return agent.Fallback, "", perhaps
}

func (f *Factory) aloneOffer(ctx context.Context) (o factory.Offer, err error) {
	agents, err := f.AgentsNow(ctx)
	if err != nil {
		return o, err
	}
	source, err := f.Source()
	if err != nil {
		return o, err
	}
	here, err := f.AgentsHere(ctx, source)
	if err != nil {
		return o, err
	}
	o.Lacks = f.CommandLacks(here)
	for _, a := range agents {
		switch {
		case a.State == cloud.Working, a.State == cloud.AtLimit, f.Able.IsAwaited(a.Name, a.Checked):
			o.Has = append(o.Has, factory.AgentOf(a.Name))
		case a.State == cloud.Failing:
			o.Lacks[factory.AgentOf(a.Name)] = a.Reason
		}
	}
	for need, fault := range f.Able.Offer(nil).Lacks {
		if strings.HasPrefix(need, cloud.OfAgent) {
			o.Lacks[need] = fault
		}
	}
	return o, nil
}

func (f *Factory) DoneAlone(ctx context.Context, a engine.Action) (name, why string, missing []string) {
	if a.Agent == "" {
		return "", "", nil
	}
	o, err := f.aloneOffer(ctx)
	if err != nil {
		return "", err.Error(), nil
	}
	name, why, is := f.doneBy(ctx, o, a)
	if is == Wanting {
		return "", factory.Nobody + why, append(o.MissingOf([]string{f.NeedOf(ctx, a.Item, a.Agent)}), f.MissingCommands(ctx, o, a)...)
	}
	return name, why, nil
}

func (f *Factory) offerAt(ctx context.Context, worker string) (o factory.Offer, machine string, err error) {
	if !f.Role.Many() {
		o, err = f.aloneOffer(ctx)
		return o, f.FullName(), err
	}
	hosts := f.Role.Known()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == worker })
	if i < 0 {
		return o, "", fmt.Errorf("%s is not there any more", worker)
	}
	o, _ = f.OfferOf(hosts[i])
	return o, cloud.Short(worker, hosts), nil
}

func (f *Factory) AuthorAt(ctx context.Context, a engine.Action, worker string, who engine.Author) (engine.Author, error) {
	if who.For != "" || a.Agent == "" {
		return who, nil
	}
	o, machine, err := f.offerAt(ctx, worker)
	if err != nil {
		return who, err
	}
	name, why, _ := f.doneBy(ctx, o, a)
	if why != "" {
		return who, errors.New(why)
	}
	if name == a.Agent {
		return who, nil
	}
	other, err := f.Agent(ctx, a.Item, name)
	if err != nil {
		return who, err
	}
	who.Agent, who.Model, who.Effort, who.Family = name, other.Model, other.Effort, other.Family
	who.For = a.Agent
	if fault := o.Lacks[f.NeedOf(ctx, a.Item, a.Agent)]; fault != "" {
		who.Reason = standsFor(a.Agent, machine, fault)
	} else {
		who.Reason = work.CannotRunOn(a.Agent, machine, o.Lacks[factory.CommandsOf(a.Agent)])
	}
	return who, nil
}

func standsFor(agent, machine, fault string) string {
	return fmt.Sprintf("agent %s is %s on %s: %s", agent, cloud.Away(fault), machine, fault)
}
