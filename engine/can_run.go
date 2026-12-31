package engine

import (
	"maps"
	"slices"
	"strings"
	"unicode"
)

type CanRun struct {
	Roles     []string
	Workflows map[string][]string `json:",omitempty"`
	Gates     map[string][]string `json:",omitempty"`
}

func (c *CanRun) lists(role string) bool { return c != nil && slices.Contains(c.Roles, role) }

func (a Applied) ListsRoles() bool { return a.set(a.Current).CanRun != nil }

func (a Applied) CanRun(machine string, said []string) (roles, unknown []string) {
	set := a.set(a.Current)
	if roles = set.MachinesRun[machine]; len(roles) == 0 {
		roles = said
	}
	for _, role := range roles {
		if !set.CanRun.lists(role) {
			unknown = append(unknown, role)
		}
	}
	return roles, unknown
}

func (a Applied) RolesWith(workflow, gate string) (roles []string, of string, byWorkflow bool) {
	of = "workflow " + workflow
	list := a.set(a.Current).CanRun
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
	list := set.CanRun
	if len(roles) == 0 || list == nil || list.Workflows == nil {
		return true
	}
	reviews := func(gate string) bool { return set.Gates[gate].Review != "" }
	for _, role := range roles {
		if !list.lists(role) || slices.ContainsFunc(list.Gates[role], reviews) {
			return true
		}
		if len(list.Workflows[role]) != 0 && slices.ContainsFunc(CallKinds, func(kind string) bool { return set.Actions.Of(kind) != nil }) {
			return true
		}
		for _, name := range list.Workflows[role] {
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
		c.rolesOf(s.CanRun)
	}
	for _, name := range slices.Sorted(maps.Keys(s.MachinesRun)) {
		for _, role := range s.MachinesRun[name] {
			if role == "" {
				c.faults.add("machines.%s.can_run names a role without a name", name)
			}
			c.listsRole("machines."+name+".can_run", role)
		}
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
		if w.looksBy(name) {
			c.faults.add("can_run: role %s lists gate %s, which is the gate of look of workflow %s, and only the prime does that", role, name, workflow)
		}
		for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
			if slices.Contains(w.Steps[step].BeforePush, name) {
				c.faults.add("can_run: role %s lists gate %s, which is in before_push of step %s of workflow %s, and that runs where the step runs", role, name, step, workflow)
			}
		}
	}
}

func (c *checker) listsRole(at, role string) {
	if role != "" && !c.set.CanRun.lists(role) {
		c.faults.add("%s names %q, which is not in the list can_run.roles of the workflows", at, role)
	}
}
