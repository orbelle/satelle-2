package host

import (
	"context"
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

type machines struct {
	hosts []cloud.Host
	whole bool
}

type duty struct {
	name     string
	always   func(*Factory, context.Context) error
	machines func(*Factory, context.Context, machines) error
	answer   func(*Factory, context.Context, cloud.Naming) error
}

var duties = []duty{
	{name: "acts", answer: func(f *Factory, ctx context.Context, n cloud.Naming) error { return f.obey(ctx, n.Acts) }},
	{name: "refusals", answer: func(f *Factory, _ context.Context, n cloud.Naming) error { return f.noteRefusals(n.Hosts) }},
	{name: "givens", machines: func(f *Factory, _ context.Context, m machines) error { return f.noteGivens(m.hosts) }},
	{name: "exceptions of others", answer: func(f *Factory, _ context.Context, n cloud.Naming) error { return f.exceptionsOf(n.Hosts, n.Head) }},
	{name: "exceptions", always: func(f *Factory, _ context.Context) error { return f.carryExceptions() }},
	{name: "agents", machines: func(f *Factory, ctx context.Context, m machines) error { return f.noteAgents(ctx, m.hosts, m.whole) }},
	{name: "limits", machines: func(f *Factory, ctx context.Context, m machines) error { return f.noteLimits(ctx, m.hosts, time.Now()) }},
	{name: "troubles", machines: func(f *Factory, ctx context.Context, m machines) error { return f.noteTroubles(ctx, m.hosts) }},
	{name: "settings", always: (*Factory).takeSettings},
	{name: "pace", always: (*Factory).notePace},
}

func (s *shift) leads(ctx context.Context, hosts []cloud.Host, n *cloud.Naming) (faults error) {
	for _, d := range s.duties {
		var err error
		switch {
		case d.always != nil:
			err = d.always(s.f, ctx)
		case d.machines != nil:
			err = d.machines(s.f, ctx, machines{hosts, n != nil})
		case n != nil:
			err = d.answer(s.f, ctx, *n)
		}
		faults = errors.Join(faults, err)
	}
	return faults
}
