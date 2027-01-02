package engine

import (
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/staff"
)

type CanRun struct {
	Roles     []string
	Workflows map[string][]string `json:",omitempty"`
	Gates     map[string][]string `json:",omitempty"`
	About     map[string]string   `json:",omitempty"`
}

const (
	OfWorkflow = "workflow"
	OfGate     = "gate"

	AtStart = "its start"
)

type RoleWork struct {
	All       bool     `json:",omitempty"`
	Workflows []string `json:",omitempty"`
	Gates     []string `json:",omitempty"`
}

func (w RoleWork) String() string {
	if w.All {
		return "every workflow"
	}
	var said []string
	for _, of := range []struct {
		kind  string
		names []string
	}{{OfWorkflow, w.Workflows}, {OfGate, w.Gates}} {
		if len(of.names) > 1 {
			of.kind += "s"
		}
		if len(of.names) != 0 {
			said = append(said, of.kind+" "+strings.Join(of.names, ", "))
		}
	}
	if len(said) == 0 {
		return "no workflow"
	}
	return strings.Join(said, "; ")
}

func (c *CanRun) read() *CanRun {
	if c == nil {
		return c
	}
	line, earlier := c.About[staff.Orchestrator]
	if !earlier && !slices.Contains(c.Roles, staff.Orchestrator) {
		return c
	}
	about := maps.Clone(c.About)
	if earlier {
		delete(about, staff.Orchestrator)
		about[staff.Lead] = line
	}
	return &CanRun{Roles: staff.MachineRoles(c.Roles), Workflows: byRole(c.Workflows), Gates: byRole(c.Gates), About: about}
}

func byRole(lists map[string][]string) map[string][]string {
	if lists == nil {
		return nil
	}
	read := map[string][]string{}
	for name, list := range lists {
		role := staff.MachineRole(name)
		read[role] = append(slices.Clone(list), read[role]...)
	}
	return read
}

func (c *CanRun) lists(role string) bool { return c != nil && slices.Contains(c.Roles, role) }

func (a Applied) ListsRoles() bool { return a.set(a.Current).CanRun != nil }

func (a Applied) CanRun(machine string, said []string) (roles, unknown []string) {
	set := a.set(a.Current)
	if roles = set.MachinesRun[machine]; len(roles) == 0 {
		roles = said
	}
	roles = staff.MachineRoles(roles)
	list := set.CanRun.read()
	for _, role := range roles {
		if !list.lists(role) {
			unknown = append(unknown, role)
		}
	}
	return roles, unknown
}

func (a Applied) Takes(roles, unknown []string) (w RoleWork) {
	list := a.set(a.Current).CanRun.read()
	switch {
	case len(roles) == 0:
		return RoleWork{All: true}
	case len(unknown) != 0 || list == nil:
		return w
	}
	for _, role := range roles {
		w.Workflows, w.Gates = append(w.Workflows, list.Workflows[role]...), append(w.Gates, list.Gates[role]...)
	}
	slices.Sort(w.Workflows)
	slices.Sort(w.Gates)
	w.Workflows, w.Gates = slices.Compact(w.Workflows), slices.Compact(w.Gates)
	return w
}

func (a Applied) ListedRoles() []string {
	list := a.set(a.Current).CanRun.read()
	if list == nil {
		return nil
	}
	return slices.Clone(list.Roles)
}

func (a Applied) About(role string) string {
	list := a.set(a.Current).CanRun.read()
	if list == nil {
		return ""
	}
	return list.About[role]
}

func (a Applied) NotTaken(takes RoleWork) (left RoleWork) {
	if takes.All {
		return left
	}
	set := a.set(a.Current)
	others := func(names, taken []string) []string {
		slices.Sort(names)
		return slices.DeleteFunc(slices.Compact(names), func(name string) bool { return slices.Contains(taken, name) })
	}
	left.Workflows = others(slices.Collect(maps.Keys(set.Workflows)), takes.Workflows)
	if list := set.CanRun.read(); list != nil {
		left.Gates = others(slices.Concat(slices.Collect(maps.Values(list.Gates))...), takes.Gates)
	}
	return left
}

func (a Applied) RolesFrom(machine string, said []string) string {
	switch {
	case len(a.set(a.Current).MachinesRun[machine]) != 0:
		return MachinesFile
	case len(said) != 0:
		return AtStart
	}
	return ""
}

func (a Applied) RolesWith(workflow, gate string) (roles []string, of string, byWorkflow bool) {
	of = "workflow " + workflow
	list := a.set(a.Current).CanRun.read()
	if list == nil || list.Workflows == nil {
		return nil, of, false
	}
	if roles = list.with(list.Gates, gate); len(roles) != 0 {
		return roles, "gate " + gate, true
	}
	return list.with(list.Workflows, workflow), of, true
}

func (a Applied) CallsAgents(roles []string) bool {
	set := a.set(a.Current)
	list := set.CanRun.read()
	if len(roles) == 0 || list == nil || list.Workflows == nil {
		return true
	}
	reviews := func(gate string) bool { return set.Gates[gate].Review != "" }
	for _, role := range staff.MachineRoles(roles) {
		if !list.lists(role) || slices.ContainsFunc(list.Gates[role], reviews) {
			return true
		}
		if len(list.Workflows[role]) != 0 && slices.ContainsFunc(CallKinds, func(kind string) bool { return set.Actions.Of(kind) != nil }) {
			return true
		}
		for _, name := range list.Workflows[role] {
			if set.Requests != nil && set.Requests.Talk != nil && set.Requests.Workflow == name {
				return true
			}
			w := set.Workflows[name]
			gates := w.gates()
			if w.Look != nil {
				gates = append(gates, w.Look.Gate)
			}
			if slices.ContainsFunc(gates, func(gate string) bool { return reviews(gate) && len(list.with(list.Gates, gate)) == 0 }) {
				return true
			}
			for _, step := range w.Steps {
				if step.Agent != "" {
					return true
				}
			}
		}
	}
	return false
}

func (g Gate) pushes() bool { return (g.Command != "" || g.Ask != "") && !g.OnlyReads }

func (s *Set) gatePushes(name string) bool {
	g, there := s.Gates[name]
	return !there || g.pushes()
}

func (s *Set) stepPushes(step Step) bool {
	return step.Agent != "" && len(step.Writes) != 0 || step.Command != "" && !step.OnlyReads || slices.ContainsFunc(step.BeforePush, s.gatePushes)
}

func (a Applied) OnlyReads(of Action) bool {
	set := a.set(of.Version)
	if of.Gate != "" {
		return set.Gates[of.Gate].OnlyReads
	}
	return set.Workflows[of.Workflow].Steps[of.Step].OnlyReads
}

func (a Applied) WorkPushes(of Action) bool {
	set := a.set(of.Version)
	switch {
	case of.Gate == ReviewGate:
		return false
	case of.Gate != "":
		return set.gatePushes(of.Gate)
	}
	step, there := set.Workflows[of.Workflow].Steps[of.Step]
	return !there || set.stepPushes(step)
}

func (a Applied) Pushes(version string, roles []string, repository string) bool {
	set, list := a.Sets[version], a.set(a.Current).CanRun
	if set == nil {
		return true
	}
	here := func(when When) bool { return when.Repository == "" || when.Repository == repository }
	gate := func(name string) bool {
		g, there := set.Gates[name]
		return there && g.pushes() && here(g.When)
	}
	works := func(name string, own func(gate string) bool) bool {
		w := set.Workflows[name]
		for _, step := range w.Steps {
			if here(step.When) && (set.stepPushes(step) || slices.ContainsFunc(slices.Concat(slices.Concat(step.Gates...), step.Needs), own)) {
				return true
			}
		}
		return slices.ContainsFunc(w.Routes, func(r Route) bool { return here(r.When) && slices.ContainsFunc(slices.Concat(r.Gates...), own) })
	}
	if len(roles) == 0 || list == nil || list.Workflows == nil || slices.ContainsFunc(roles, func(role string) bool { return !list.lists(role) }) {
		return slices.ContainsFunc(slices.Collect(maps.Keys(set.Workflows)), func(name string) bool { return works(name, gate) })
	}
	unlisted := func(name string) bool { return gate(name) && len(list.with(list.Gates, name)) == 0 }
	return slices.ContainsFunc(roles, func(role string) bool {
		return slices.ContainsFunc(list.Gates[role], gate) ||
			slices.ContainsFunc(list.Workflows[role], func(name string) bool { return works(name, unlisted) })
	})
}

func (a Applied) RunsCommands() map[string]bool {
	agents := map[string]bool{}
	for _, w := range a.set(a.Current).Workflows {
		for _, step := range w.Steps {
			if step.Agent != "" && len(step.Commands) != 0 {
				agents[step.Agent] = true
			}
		}
	}
	return agents
}

func (c *CanRun) with(lists map[string][]string, name string) (roles []string) {
	for _, role := range c.Roles {
		if slices.Contains(lists[role], name) {
			roles = append(roles, role)
		}
	}
	return roles
}

func (c *checker) canRun() {
	s := c.set
	if s.CanRun != nil {
		c.namesLead(s.CanRun)
		c.rolesOf(s.CanRun.read())
	}
	for _, name := range slices.Sorted(maps.Keys(s.MachinesRun)) {
		for _, role := range s.MachinesRun[name] {
			if role == "" {
				c.faults.add("machines.%s.can_run names a role without a name", name)
			}
			c.listsRole("machines."+name+".can_run", staff.MachineRole(role))
		}
	}
}

func (c *checker) namesLead(list *CanRun) {
	about := slices.Collect(maps.Keys(list.About))
	for _, of := range []struct {
		key   string
		names []string
	}{{"roles", list.Roles}, {"about", about}} {
		if !slices.Contains(of.names, staff.Orchestrator) {
			continue
		}
		if slices.Contains(of.names, staff.Lead) {
			c.faults.add("can_run: %s lists both lead and orchestrator, and they are the same role: keep lead", of.key)
		}
		at := "can_run." + of.key + ".orchestrator: " + staff.LeadNow
		if file := c.set.From["table can_run"]; file != "" {
			at = file + ": " + at
		}
		c.notes.add("%s", at)
	}
}

func (c *checker) rolesOf(list *CanRun) {
	if len(list.Roles) == 0 {
		c.faults.add("can_run: roles names no role")
	}
	for _, role := range list.Roles {
		if role == "" || strings.ContainsFunc(role, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			c.faults.add("can_run: roles names %q, and a role is one word without a comma", role)
		}
		for _, name := range list.Workflows[role] {
			if _, there := c.set.Workflows[name]; !there {
				c.faults.add("can_run: role %s lists workflow %q, which is not there", role, name)
			}
		}
		for _, name := range list.Gates[role] {
			c.listedGate(role, name)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(list.About)) {
		if !list.lists(role) {
			c.faults.add("can_run: about has a line for role %q, which is not in the list can_run.roles", role)
		}
		if strings.ContainsAny(list.About[role], "\n\r") {
			c.faults.add("can_run: about.%s is longer than one line", role)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.set.Workflows)) {
		if len(list.with(list.Workflows, name)) == 0 {
			c.faults.add("workflow %s is in no role of can_run.roles", name)
		}
	}
}

func (c *checker) listedGate(role, name string) {
	if _, there := c.set.Gates[name]; !there {
		c.faults.add("can_run: role %s lists gate %q, which is not there", role, name)
	}
	for _, workflow := range slices.Sorted(maps.Keys(c.set.Workflows)) {
		w := c.set.Workflows[workflow]
		if w.looksBy(name) && c.set.Gates[name].Review == "" {
			c.faults.add("can_run: role %s lists gate %s, which is a command and the gate of look of workflow %s, and only the prime does that", role, name, workflow)
		}
		for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
			if slices.Contains(w.Steps[step].BeforePush, name) {
				c.faults.add("can_run: role %s lists gate %s, which is in before_push of step %s of workflow %s, and that runs where the step runs", role, name, step, workflow)
			}
		}
	}
}

func (c *checker) listsRole(at, role string) {
	if role != "" && !c.set.CanRun.read().lists(role) {
		c.faults.add("%s names %q, which is not in the list can_run.roles of the workflows", at, role)
	}
}
