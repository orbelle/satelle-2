package main

import (
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const noLine = "the factory gave no line"

func (c call) role(dir string) error {
	var ask factory.RoleAsk
	switch {
	case len(c.args) == 0:
	case c.args[0] == "--machine" && len(c.args) <= 2:
		ask.OfMachine = true
		if len(c.args) == 2 {
			ask.Machine = c.args[1]
		}
		if len(c.args) == 2 && ask.Machine == "" {
			return errUsage
		}
	case len(c.args) == 1 && c.args[0] != "" && !strings.HasPrefix(c.args[0], "-"):
		ask.Role = c.args[0]
	default:
		return errUsage
	}
	told, err := factory.Roles(c.ctx, dir, ask, warned)
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(told)
	}
	c.tellsRoles(told, ask)
	return nil
}

func (c call) tellsRoles(told factory.RolesTold, ask factory.RoleAsk) {
	for _, line := range []string{told.Renamed, told.Lacks, told.Choose} {
		if line != "" {
			c.say("%s", plain(line))
		}
	}
	for _, f := range told.Several {
		c.say("  %s, in %s", plain(f.Name), plain(f.Folder))
	}
	if f := told.Factory; f != nil {
		c.say("factory %s, in %s", plain(f.Name), plain(f.Folder))
	}
	if ask.OfMachine {
		if told.Machine != nil {
			c.tellsMachine(*told.Machine)
		}
		return
	}
	if ask.Role != "" {
		for _, r := range told.Roles {
			c.tellsRole(r, told.Factory != nil)
		}
	} else if len(told.Roles) != 0 {
		var rows [][]string
		for _, r := range told.Roles {
			rows = append(rows, []string{plain(r.Name), strings.Join(linesOf(r), "; "), strings.Join(holdsOf(r), ", ")})
		}
		c.table(rows)
	}
	if m := told.Machine; m != nil {
		c.tellsMachine(*m)
	}
}

func linesOf(r factory.RoleTold) (lines []string) {
	if r.Program != nil {
		lines = append(lines, r.Program.Line)
	}
	switch {
	case r.Line != "":
		lines = append(lines, "the factory says: "+plain(r.Line))
	case r.Listed:
		lines = append(lines, noLine)
	}
	return lines
}

func holdsOf(r factory.RoleTold) (holds []string) {
	if r.Called {
		holds = append(holds, "this machine is called so")
	}
	if r.Has {
		holds = append(holds, "this machine has this role")
	}
	return holds
}

func (c call) list(title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	c.say("%s:", title)
	for _, line := range lines {
		c.say("  - %s", plain(line))
	}
}

func (c call) tellsRole(r factory.RoleTold, inFactory bool) {
	name := plain(r.Name)
	c.say("%s: %s", name, strings.Join(linesOf(r), "; "))
	if r.Program != nil {
		c.list("does", r.Program.Does)
		c.list("does not", r.Program.Not)
		c.list("why", r.Program.Why)
	}
	switch {
	case r.Takes != nil:
		c.say("in this factory the role %s takes %s", name, plain(r.Takes.String()))
	case inFactory:
		c.say("this factory lists no role %s in can_run.roles", name)
	}
	for _, line := range holdsOf(r) {
		c.say("%s", line)
	}
}

func (c call) tellsMachine(m factory.MachineAs) {
	h := cloud.Host{Prime: m.Leads, HandedBack: m.HandedBack, Gone: m.Gone}
	c.say("machine %s: %s", plain(m.Name), roleOf(h, m.CanRun))
	if m.Removed {
		c.say("  %s", wasRemoved)
	}
	if m.Note != "" {
		c.say("  %s", plain(m.Note))
	}
	if len(m.CanRun.Roles) == 0 {
		c.say("  roles: none, neither from %s nor from %s", engine.MachinesFile, engine.AtStart)
	} else {
		c.say("  roles: %s, from %s", plain(strings.Join(m.CanRun.Roles, ", ")), m.From)
	}
	if len(m.CanRun.Unknown) != 0 {
		c.say("  gets no work: the workflows do not list %s", plain(strings.Join(m.CanRun.Unknown, ", ")))
	}
	if said := renamed(m.CanRun); said != "" {
		c.say("  %s", said)
	}
	c.say("  by its roles it %s", plain(takesOf(m.CanRun)))
	leaves := m.Leaves.String()
	if len(m.Leaves.Workflows)+len(m.Leaves.Gates) == 0 {
		leaves = "nothing"
	}
	c.say("  by its roles it leaves %s", plain(leaves))
	if m.Joined == nil {
		return
	}
	c.say("  apart from its roles, it joined with satelle join --as %s, and does %s", m.Joined.As, plain(m.Joined.Does))
	for _, line := range m.Joined.Leaves {
		c.say("    - %s", line)
	}
	if len(m.Joined.Leaves) == 0 {
		c.say("    - it leaves nothing for that reason")
	}
}
