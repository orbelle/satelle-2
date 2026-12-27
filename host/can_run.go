package host

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const CanRunAtStart = "SATELLE_CAN_RUN"

const heldBack = "no work is given out while the applied files have labels or label_wait"

type CanRun struct {
	Roles   []string `json:",omitempty"`
	Unknown []string `json:",omitempty"`
}

func (c CanRun) String() string {
	switch {
	case len(c.Unknown) != 0:
		return "gets no work: " + c.unlisted()
	case len(c.Roles) != 0:
		return "can run " + strings.Join(c.Roles, ", ")
	}
	return "can run every role"
}

func (c CanRun) unlisted() string {
	roles := "role"
	if len(c.Unknown) > 1 {
		roles = "roles"
	}
	return fmt.Sprintf("%s names %s %s, which the workflows do not list", CanRunAtStart, roles, strings.Join(c.Unknown, ", "))
}

func (c CanRun) lacks(role string) string {
	switch {
	case engine.MayRun(role, c.Roles, c.Unknown):
		return ""
	case len(c.Unknown) != 0:
		return c.unlisted()
	}
	return fmt.Sprintf("it can run %s, and not %s", strings.Join(c.Roles, ", "), role)
}

func (c CanRun) handsBack() bool {
	return len(c.Roles) != 0 && !slices.Contains(c.Roles, engine.Orchestrator)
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

func (f *Factory) canRunIn(applied engine.Applied, h cloud.Host) (c CanRun) {
	name, said := h.Machine, f.begun.CanRun
	if h.This {
		name = f.fullName()
	} else {
		o, _ := offered(h)
		said = o.CanRun
	}
	c.Roles, c.Unknown = applied.CanRun(name, said)
	return c
}

func (f *Factory) canRun(h cloud.Host) (c CanRun) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { c = f.canRunIn(applied, h) })
	return c
}

func (f *Factory) showsRoles(h cloud.Host) (c CanRun, shown bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		c = f.canRunIn(applied, h)
		shown = applied.ListsRoles() || len(c.Roles) != 0
	})
	return c, shown
}

func (f *Factory) hostOf(who string, hosts []cloud.Host) cloud.Host {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == who }); i >= 0 && who != f.me() {
		return hosts[i]
	}
	return cloud.Host{This: true}
}

func (f *Factory) lacksRoleOf(applied engine.Applied, schedule string, h cloud.Host) string {
	c := f.canRunIn(applied, h)
	for _, role := range applied.RolesOf(schedule) {
		if why := c.lacks(role); why != "" {
			return why
		}
	}
	return ""
}

func (f *Factory) runsSchedule(schedule, who string) (may bool) {
	h := f.hostOf(who, f.role.known())
	f.Book.View(func(applied engine.Applied, _ engine.State) { may = f.lacksRoleOf(applied, schedule, h) == "" })
	return may
}

func (f *Factory) withoutRole(a engine.Action, serving bool) string {
	if a.ForRole == "" || !a.Works() && a.Kind != engine.KindCheck {
		return ""
	}
	hosts := f.role.known()
	if !f.role.many() {
		hosts, serving = []cloud.Host{{This: true}}, true
	}
	for _, h := range hosts {
		there := h.Serves && !h.Gone
		if h.This {
			there = serving
		}
		if there && !h.TakesNone() && f.canRun(h).lacks(a.ForRole) == "" {
			return ""
		}
	}
	return "waits for a machine that can run " + a.ForRole + ": " + engine.WorkOf(a.Gate)
}

func (f *Factory) yieldsRole(ctx context.Context, n cloud.Naming) error {
	me := thisOf(n.Hosts)
	if !me.Leads() || me.HandedBack || !f.canRun(me).handsBack() {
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
