package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) doneBy(ctx context.Context, o offer, a engine.Action) (name, why string, is refusing) {
	need := f.needOf(ctx, a.Item, a.Agent)
	if fault := o.Lacks[need]; fault == "" || !cloud.Replaced(fault) {
		return a.Agent, "", perhaps
	}
	agent, err := f.agent(ctx, a.Item, a.Agent)
	if err != nil || agent.Fallback == "" {
		return a.Agent, "", perhaps
	}
	other, err := f.agent(ctx, a.Item, agent.Fallback)
	if err != nil {
		return "", err.Error(), perhaps
	}
	why, _ = o.hasNot([]string{need})
	if a.OtherFamily && slices.Contains(a.Families, other.Family) {
		return "", fmt.Sprintf("%s, and its fallback %s is of the family %s, which did the work", why, agent.Fallback, other.Family), wanting
	}
	if also, surely := o.hasNot([]string{f.needOf(ctx, a.Item, agent.Fallback)}); surely {
		return "", why + ", and its fallback does not take over: " + also, wanting
	} else if also != "" {
		return "", why + ", and its fallback does not take over: " + also, perhaps
	}
	if limit, reached := f.limit(agent.Fallback, other); reached {
		return "", fmt.Sprintf("%s, and its fallback %s is at its limit until %s", why, agent.Fallback, limit.Until.Local().Format(time.RFC3339)), perhaps
	}
	return agent.Fallback, "", perhaps
}

func (f *Factory) aloneOffer(ctx context.Context) (o offer, err error) {
	agents, err := f.agentsNow(ctx)
	if err != nil {
		return o, err
	}
	o.Lacks = map[string]string{}
	for _, a := range agents {
		switch a.State {
		case cloud.Working, cloud.AtLimit:
			o.Has = append(o.Has, agentOf(a.Name))
		case cloud.Failing:
			o.Lacks[agentOf(a.Name)] = a.Reason
		}
	}
	return o, nil
}

func (f *Factory) doneAlone(ctx context.Context, a engine.Action) (name, why string) {
	if a.Agent == "" {
		return "", ""
	}
	o, err := f.aloneOffer(ctx)
	if err != nil {
		return "", err.Error()
	}
	name, why, is := f.doneBy(ctx, o, a)
	if is == wanting {
		return a.Agent, ""
	}
	return name, why
}

func (f *Factory) offerAt(ctx context.Context, worker string) (o offer, machine string, err error) {
	if !f.role.many() {
		o, err = f.aloneOffer(ctx)
		return o, f.fullName(), err
	}
	hosts := f.role.known()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == worker })
	if i < 0 {
		return o, "", fmt.Errorf("%s is not there any more", worker)
	}
	o, _ = f.offerOf(hosts[i])
	return o, cloud.NameOf(hosts, hosts[i].ID), nil
}

func (f *Factory) authorAt(ctx context.Context, a engine.Action, worker string, who engine.Author) (engine.Author, error) {
	if who.For != "" || a.Agent == "" {
		return who, nil
	}
	o, machine, err := f.offerAt(ctx, worker)
	if err != nil {
		return who, err
	}
	name, why, is := f.doneBy(ctx, o, a)
	if is == wanting && !f.role.many() {
		return who, nil
	}
	if why != "" {
		return who, errors.New(why)
	}
	if name == a.Agent {
		return who, nil
	}
	other, err := f.agent(ctx, a.Item, name)
	if err != nil {
		return who, err
	}
	who.Agent, who.Model, who.Effort, who.Family = name, other.Model, other.Effort, other.Family
	who.For, who.Reason = a.Agent, standsFor(a.Agent, machine, o.Lacks[f.needOf(ctx, a.Item, a.Agent)])
	return who, nil
}

func standsFor(agent, machine, fault string) string {
	return fmt.Sprintf("agent %s is %s on %s: %s", agent, away(fault), machine, fault)
}
