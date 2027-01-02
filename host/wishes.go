package host

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (f *Factory) Tell(id, text string, by engine.Actor) (uint64, error) {
	return f.Book.Tell(id, veil(text), by)
}

func (f *Factory) AnswerWish(message uint64, text string, by engine.Actor) error {
	return f.Book.AnswerWish(message, veil(text), by)
}

func (f *Factory) DeclineWish(message uint64, affects, reason string, by engine.Actor) error {
	return f.Book.DeclineWish(message, strings.TrimSpace(veil(affects)), veil(reason), by)
}

func (f *Factory) TellMachines(ctx context.Context, to engine.Recipient, until time.Time, text string, from *Carried, by engine.Actor) (uint64, error) {
	if to.Machine != "" {
		h, _, err := f.hostNamed(ctx, to.Machine)
		if err != nil {
			return 0, err
		}
		to.Machine = recordedAs(h)
	}
	sender, err := f.sender(ctx, from)
	if err != nil {
		return 0, err
	}
	return f.Book.TellMachines(to, until, veil(text), sender, by)
}

func (f *Factory) sender(ctx context.Context, from *Carried) (s engine.Sender, err error) {
	c, err := f.Config(ctx)
	if err != nil {
		return s, err
	}
	s.Factory = c.Name
	if from == nil {
		h := f.self()
		if h.ID == 0 {
			h.Machine = f.fullName()
		}
		s.Machine, s.Role, s.Program = recordedAs(h), staff.Lead, agentAround()
		return s, nil
	}
	if i := slices.IndexFunc(from.Hosts, func(h cloud.Host) bool { return h.ID == from.Host }); i >= 0 {
		s.Machine, s.Role = recordedAs(from.Hosts[i]), staff.Worker
		if from.Hosts[i].Prime {
			s.Role = staff.Lead
		}
	}
	if _, known := adapters[from.By]; known && from.Kind == ledger.KindAgent {
		s.Program = from.By
	}
	return s, nil
}

func (f *Factory) ForThisMachine(ctx context.Context) ([]engine.ToMachines, error) {
	applied, err := f.Book.Applied()
	if err != nil {
		return nil, err
	}
	at, err := f.machineAs(ctx, applied, Config{}, "")
	if err != nil {
		return nil, err
	}
	if at.Joined != nil && at.Note != "" && f.notices != nil {
		f.notices(at.Note)
	}
	this, name := f.self().ID, f.fullName()
	is := func(to engine.Recipient) bool {
		switch {
		case to.All:
			return true
		case to.Role == staff.Lead:
			return at.Leads
		case to.Role == staff.Worker:
			return !at.Leads
		case to.Role != "":
			return slices.Contains(at.CanRun.Roles, to.Role)
		}
		if h, numbered := cloud.Recorded(to.Machine); numbered {
			return h.ID == this
		}
		return to.Machine == name
	}
	var all []engine.ToMachines
	f.Book.View(func(_ engine.Applied, state engine.State) { all = engine.ForMachines(state, time.Now(), is) })
	return all, nil
}
