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
	}
	for _, name := range slices.Sorted(maps.Keys(c.set.Workflows)) {
		if len(list.with(name)) == 0 {
			c.faults.add("workflow %s is in no role of can_run.roles", name)
		}
	}
}

func (c *checker) listsRole(at, role string) {
	if role != "" && !c.set.CanRun.lists(role) {
		c.faults.add("%s names %q, which is not in the list can_run.roles of the workflows", at, role)
	}
}
