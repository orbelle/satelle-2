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

func (c CanRun) lacksWorkflow(workflow string, roles []string) string {
	can := strings.Join(c.Roles, ", ")
	switch {
	case len(c.Roles) == 0:
		return ""
	case len(c.Unknown) != 0:
		return c.unlisted()
	case slices.ContainsFunc(c.Roles, func(role string) bool { return slices.Contains(roles, role) }):
		return ""
	case len(roles) == 0:
		return fmt.Sprintf("it can run %s, and no role lists workflow %s", can, workflow)
	}
	return fmt.Sprintf("it can run %s, and workflow %s is for %s", can, workflow, strings.Join(roles, " or "))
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

func (f *Factory) rolesWith(workflow string) (roles []string, byWorkflow bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { roles, byWorkflow = applied.RolesWith(workflow) })
	return roles, byWorkflow
}

func (f *Factory) staysOnPrime(a engine.Action) bool {
	if a.Prime || a.Look != nil || f.applies(a) {
		return true
	}
	target, err := f.target(a.Item)
	return err == nil && target == ""
}

func (f *Factory) lacksRole(a engine.Action, h cloud.Host, prime bool) string {
	roles, byWorkflow := f.rolesWith(a.Workflow)
	if !byWorkflow {
		return f.canRun(h).lacks(a.ForRole)
	}
	why := f.canRun(h).lacksWorkflow(a.Workflow, roles)
	if why != "" && prime && f.staysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) lacksRoleOf(applied engine.Applied, schedule string, h cloud.Host) string {
	c := f.canRunIn(applied, h)
	if _, byWorkflow := applied.RolesWith(""); byWorkflow {
		s := applied.Sets[applied.Current].Schedules[schedule]
		if s.On != engine.OnMachine {
			return ""
		}
		roles, _ := applied.RolesWith(s.Workflow)
		return c.lacksWorkflow(s.Workflow, roles)
	}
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

func (f *Factory) there(serving bool) (hosts []cloud.Host) {
	if !f.role.many() {
		return []cloud.Host{{This: true}}
	}
	for _, h := range f.role.known() {
		there := h.Serves && !h.Gone
		if h.This {
			there = serving
		}
		if there && !h.TakesNone() {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func waitsFor(workflow string, roles []string) string {
	if len(roles) == 0 {
		return "waits for a machine without roles, because no role lists workflow " + workflow
	}
	return "waits for a machine that can run " + strings.Join(roles, " or ")
}

func (f *Factory) withoutRole(a engine.Action, serving bool) string {
	if !a.Works() && a.Kind != engine.KindCheck {
		return ""
	}
	roles, byWorkflow := f.rolesWith(a.Workflow)
	if !byWorkflow {
		if a.ForRole == "" {
			return ""
		}
		roles = []string{a.ForRole}
	} else if f.staysOnPrime(a) {
		return ""
	}
	if slices.ContainsFunc(f.there(serving), func(h cloud.Host) bool { return f.lacksRole(a, h, false) == "" }) {
		return ""
	}
	return waitsFor(a.Workflow, roles) + ": " + engine.WorkOf(a.Gate)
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
