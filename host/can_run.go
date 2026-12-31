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

const heldBack = "no work is given out while the applied files have keys that are not read any more"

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

func (c CanRun) lacksRoles(roles []string, of string) string {
	can := strings.Join(c.Roles, ", ")
	switch {
	case len(c.Roles) == 0:
		return ""
	case len(c.Unknown) != 0:
		return c.unlisted()
	case slices.ContainsFunc(c.Roles, func(role string) bool { return slices.Contains(roles, role) }):
		return ""
	case len(roles) == 0:
		return fmt.Sprintf("it can run %s, and no role lists %s", can, of)
	}
	return fmt.Sprintf("it can run %s, and %s is for %s", can, of, strings.Join(roles, " or "))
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

func (f *Factory) machineOf(h cloud.Host) string {
	if h.This {
		return f.fullName()
	}
	return h.Machine
}

func (f *Factory) canRunIn(applied engine.Applied, h cloud.Host) (c CanRun) {
	said := f.begun.CanRun
	if !h.This {
		o, _ := offered(h)
		said = o.CanRun
	}
	c.Roles, c.Unknown = applied.CanRun(f.machineOf(h), said)
	return c
}

func (f *Factory) canRun(h cloud.Host) (c CanRun) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { c = f.canRunIn(applied, h) })
	return c
}

func (f *Factory) callsAgents(h cloud.Host) (calls bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		calls = applied.CallsAgents(f.canRunIn(applied, h).Roles)
	})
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

func (f *Factory) rolesWith(a engine.Action) (roles []string, of string, byWorkflow bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		roles, of, byWorkflow = applied.RolesWith(a.Workflow, a.Gate)
	})
	return roles, of, byWorkflow
}

func (f *Factory) lead() cloud.Host {
	if prime, named := cloud.PrimeOf(f.role.known()); named {
		return prime
	}
	return cloud.Host{This: true}
}

func (f *Factory) isLead(h cloud.Host) bool {
	lead := f.lead()
	return h.This == lead.This && (h.This || h.ID == lead.ID)
}

func (f *Factory) rolesDecide(workflow, gate string) bool {
	roles, _, _ := f.rolesWith(engine.Action{Workflow: workflow, Gate: gate})
	lead := f.lead()
	return len(roles) != 0 && len(f.canRun(lead).Roles) != 0 && (len(f.role.known()) > 1 || !f.callsAgents(lead))
}

func (f *Factory) withoutCommits(a engine.Action) bool {
	target, err := f.target(a.Item)
	return a.Kind == ofTalk || err == nil && target == ""
}

func (f *Factory) byRole(a engine.Action) bool {
	return a.Agent != "" && !a.Prime && (a.Look != nil || f.withoutCommits(a)) && f.rolesDecide(a.Workflow, a.Gate)
}

func (f *Factory) staysOnPrime(a engine.Action) bool {
	return a.Prime || f.applies(a) || (a.Look != nil || f.withoutCommits(a)) && !f.byRole(a)
}

func (f *Factory) roleless(h cloud.Host) bool { return !f.isLead(h) && len(f.canRun(h).Roles) == 0 }

func (f *Factory) lacksRole(a engine.Action, h cloud.Host, prime bool) string {
	roles, of, _ := f.rolesWith(a)
	if f.roleless(h) && f.byRole(a) {
		return fmt.Sprintf("it has no roles, and a session of %s goes here only to a machine with a role for it", of)
	}
	why := f.canRun(h).lacksRoles(roles, of)
	if why != "" && prime && f.staysOnPrime(a) {
		return ""
	}
	return why
}

func (f *Factory) lacksRoleOf(applied engine.Applied, schedule string, h cloud.Host) string {
	set := applied.Sets[applied.Current]
	if set == nil || set.Schedules[schedule].On != engine.OnMachine {
		return ""
	}
	roles, of, _ := applied.RolesWith(set.Schedules[schedule].Workflow, "")
	return f.canRunIn(applied, h).lacksRoles(roles, of)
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
	if why := f.noneFor(a, serving); why != "" {
		return why + ": " + engine.WorkOf(a.Gate)
	}
	return ""
}

func (f *Factory) noneFor(a engine.Action, serving bool) string {
	roles, _, byWorkflow := f.rolesWith(a)
	if !byWorkflow || f.staysOnPrime(a) {
		return ""
	}
	if slices.ContainsFunc(f.there(serving), func(h cloud.Host) bool { return f.lacksRole(a, h, false) == "" }) {
		return ""
	}
	return waitsFor(a.Workflow, roles)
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
