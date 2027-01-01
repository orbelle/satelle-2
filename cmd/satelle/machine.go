package main

import (
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (c call) machineCheck(f *host.Factory) error {
	name, found, err := f.CheckMachine(c.ctx, c.args[0])
	if err != nil {
		return err
	}
	for _, p := range found.Parts {
		line := p.Name + ": passed"
		if !p.Passed {
			line = p.Name + ": failed"
		}
		if p.Why != "" {
			line += ": " + p.Why
		}
		if _, err := fmt.Fprintln(c.out, line); err != nil {
			return err
		}
	}
	if found.State != cloud.CheckPassed {
		return fmt.Errorf("%s gets no work: %s", name, found.Says())
	}
	_, err = fmt.Fprintf(c.out, "the machine check of %s has passed\n", name)
	return err
}

func (c call) machineTools(f *host.Factory) error {
	if err := factory.MachineMayAct(f.Root, "machine tools"); err != nil {
		return err
	}
	return f.InstallTools(c.ctx, func(line string) { c.say("%s", line) }, warned)
}

func (c call) fetch(f *host.Factory) error {
	factory := len(c.args) == 1
	if factory && c.args[0] != "factory" {
		return errUsage
	}
	return f.Fetch(c.ctx, factory)
}

func (c call) machineChanged(f *host.Factory) error {
	by, err := c.change(f, "machine changed", c.args[1])
	if err != nil {
		return err
	}
	name, err := f.MachineChanged(c.ctx, c.args[0], c.args[1], strings.Join(c.args[2:], " "), by.Actor)
	if err != nil {
		return err
	}
	c.say("%s can do the steps and gates of %s again", name, c.args[1])
	return nil
}
