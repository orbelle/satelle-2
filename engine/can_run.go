package engine

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"unicode"
)

type CanRun struct {
	Roles     []string
	Default   string
	Workflows map[string][]string `json:",omitempty"`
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

func (a Applied) RolesWith(workflow string) (roles []string, byWorkflow bool) {
	list := a.set(a.Current).CanRun
	if list == nil || list.Workflows == nil {
		return nil, false
	}
	return list.with(workflow), true
}

func (c *CanRun) with(workflow string) (roles []string) {
	for _, role := range c.Roles {
		if slices.Contains(c.Workflows[role], workflow) {
			roles = append(roles, role)
		}
	}
	return roles
}

func MayRun(role string, roles, unknown []string) bool {
	return len(roles) == 0 || len(unknown) == 0 && slices.Contains(roles, role)
}

func (s *Set) roleOf(step Step, g Gate) string {
	if s.CanRun == nil || s.CanRun.Workflows != nil {
		return ""
	}
	if role := cmp.Or(g.Role, step.Role); s.CanRun.lists(role) {
		return role
	}
	return s.CanRun.Default
}

func (a Applied) RolesOf(schedule string) (roles []string) {
	set := a.set(a.Current)
	s := set.Schedules[schedule]
	if s.On != OnMachine {
		return nil
	}
	flow := set.Workflows[s.Workflow]
	for name, step := range flow.Steps {
		if step.Agent != "" || step.Command != "" {
			roles = include(roles, set.roleOf(step, Gate{}))
		}
		gates := slices.Concat(append(slices.Clone(step.Gates), step.Needs)...)
		for _, r := range flow.Routes {
			if flow.covers(r, name) {
				gates = append(gates, slices.Concat(r.Gates...)...)
			}
		}
		for _, gate := range gates {
			if g := set.Gates[gate]; g.Person == "" {
				roles = include(roles, set.roleOf(step, g))
			}
		}
	}
	slices.Sort(roles)
	return roles
}

func (c *checker) canRun() {
	s := c.set
	byWorkflow := s.CanRun != nil && s.CanRun.Workflows != nil
	if list := s.CanRun; list != nil {
		if len(list.Roles) == 0 {
			c.faults.add("can_run: roles names no role")
		}
		for i, role := range list.Roles {
			if role == "" || strings.ContainsFunc(role, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
				c.faults.add("can_run: roles names %q, and a role is one word without a comma", role)
			}
			if slices.Contains(list.Roles[:i], role) {
				c.faults.add("can_run: roles names %q twice", role)
			}
		}
		if byWorkflow {
			c.workflowsOf(list)
		} else if !list.lists(list.Default) {
			c.faults.add("can_run: default is %q, which is not one of its roles, and work that names no role belongs to it", list.Default)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		w := s.Workflows[name]
		for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
			c.roleAt("workflow "+name+", step "+step+": role", w.Steps[step].Role, byWorkflow)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Gates)) {
		c.roleAt("gate "+name+": role", s.Gates[name].Role, byWorkflow)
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

func (c *checker) workflowsOf(list *CanRun) {
	for _, role := range list.Roles {
		for _, name := range list.Workflows[role] {
			if _, there := c.set.Workflows[name]; !there {
				c.faults.add("can_run: role %s lists workflow %q, which is not there", role, name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.set.Workflows)) {
		if len(list.with(name)) == 0 {
			c.faults.add("workflow %s is in no role of can_run.roles", name)
		}
	}
	if list.Default != "" {
		c.standsBeside("can_run: default")
	}
}

func (c *checker) standsBeside(key string) {
	c.faults.add("%s stands beside roles that list workflows: take it out", key)
}

func (c *checker) roleAt(at, role string, byWorkflow bool) {
	if byWorkflow && role != "" {
		c.standsBeside(at)
		return
	}
	c.listsRole(at, role)
}

func (c *checker) listsRole(at, role string) {
	if role != "" && !c.set.CanRun.lists(role) {
		c.faults.add("%s names %q, which is not in the list can_run.roles of the workflows", at, role)
	}
}
