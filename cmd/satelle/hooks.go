package main

import (
	"errors"
	"strings"

	"github.com/orbelle/satelle/v2/host/factory"
)

const installHooks = "install hooks"

func (c call) installHooks(here string) error {
	if len(c.args) != 0 {
		return errUsage
	}
	return errors.Join(c.hooks(here)...)
}

func (c call) hooks(here string) (faults []error) {
	all, err := factory.InstallHooks(c.ctx, here, c.knows)
	if err != nil {
		return []error{err}
	}
	for _, made := range all {
		hooks := strings.Join(made.Hooks, ", ")
		c.tookAway(made.Briefing)
		switch {
		case made.Changed:
			c.say("wrote %s: it has the hooks of %s: %s", made.Path, made.Program, hooks)
			c.say("commit that file, so that every checkout of the repository has it")
		case made.Err == nil:
			c.say("nothing to change: %s has the hooks of %s: %s", made.Path, made.Program, hooks)
		}
		if by := made.Ignored; by != nil {
			c.say("git ignores %s, so no other checkout gets it: line %s of %s is %s", made.Path, by.Line, by.File, plain(by.Text))
			c.say("take that line out, or add the file with git add --force")
		}
		if made.Err != nil {
			faults = append(faults, made.Err)
		}
	}
	return faults
}

func (c call) firstHooks(top string) {
	for _, fault := range c.hooks(top) {
		c.say("%s", plain(fault.Error()))
	}
}

func (c call) tookAway(b factory.Briefing) {
	for _, h := range b.Taken {
		c.say("took away the hook of %s that calls %s", h.Event, plain(h.Calls))
	}
}
