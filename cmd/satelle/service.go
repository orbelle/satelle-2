package main

import (
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

const byHand = "a serve started by hand works for this factory, and the service waits until it ends"

func (c call) serviceMay(here, act string, most int) error {
	if len(c.args) > most {
		return errUsage
	}
	return ofMachine(here, "service "+act)
}

func (c call) folder(here string) string {
	if len(c.args) != 0 {
		return c.args[0]
	}
	return here
}

func (c call) serviceInstall(here string) error {
	if err := c.serviceMay(here, "install", 3); err != nil {
		return err
	}
	anew, way := false, ""
	for args := c.args; len(args) != 0; args = args[1:] {
		switch {
		case args[0] == "--replace" && !anew:
			anew = true
		case args[0] == "--give-way" && way == "" && len(args) > 1 && (args[1] == factory.GiveWayOn || args[1] == factory.GiveWayOff):
			way, args = args[1], args[1:]
		default:
			return errUsage
		}
	}
	did, err := factory.Install(c.ctx, anew, way)
	for _, what := range did {
		c.say("%s", what)
	}
	if err != nil {
		return err
	}
	if len(did) == 0 {
		c.say("the service is already right")
	}
	if root, err := factory.Find(here); err == nil {
		c.give(root)
	}
	if lacks, fix := factory.BootLacks(c.ctx); lacks != nil {
		c.say("it does not start at boot yet: %s\n       an administrator sets that: %s", factory.Veiled(lacks), fix)
	}
	roots, err := factory.Factories()
	if err != nil {
		return err
	}
	if len(roots) == 0 {
		c.say("no factory is given to it yet: satelle service add DIR")
	}
	for _, root := range roots {
		if host.ServedByHand(root) {
			c.say("%s: %s", root, byHand)
		}
	}
	return nil
}

func (c call) give(root string) bool {
	said, err := factory.Give(root)
	if err != nil {
		said = "not given to the service: " + factory.Veiled(err).Error()
	}
	if said != "" {
		c.say("%s", said)
	}
	return err == nil
}

func (c call) serviceRemove(here string) error {
	if err := c.serviceMay(here, "remove", 0); err != nil {
		return err
	}
	did, err := factory.Remove(c.ctx)
	for _, what := range did {
		c.say("%s", what)
	}
	if err == nil && len(did) == 0 {
		c.say("there is no service to remove")
	}
	return err
}

func (c call) serviceAdd(here string) error {
	if err := c.serviceMay(here, "add", 1); err != nil {
		return err
	}
	root, err := factory.Find(c.folder(here))
	if err != nil {
		return err
	}
	said, err := factory.Give(root)
	if err != nil {
		return err
	}
	if said == "" {
		said = root + " was already given to the service"
	}
	c.say("%s", said)
	return nil
}

func (c call) serviceDrop(here string) error {
	if err := c.serviceMay(here, "drop", 1); err != nil {
		return err
	}
	dir := c.folder(here)
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	roots, err := factory.Factories()
	if err != nil {
		return err
	}
	if found, err := factory.Find(dir); err == nil && !slices.Contains(roots, root) {
		root = found
	}
	if err := factory.Drop(root); err != nil {
		return err
	}
	c.say("%s is taken from the service", root)
	return nil
}

func (c call) serviceRun(here string) error {
	if err := c.serviceMay(here, "run", 0); err != nil {
		return err
	}
	logged(version())
	handed, err := host.Work(c.ctx, Version, version(), c.opener, c.carries, logged)
	return c.goesOn(err, handed...)
}

func ofService(s factory.Service) (lines []string) {
	sound := true
	for _, part := range s.Parts {
		switch {
		case !part.Works:
			sound = false
			lines = append(lines, part.What+": "+part.Fault+": "+part.Fix)
		case part.Note != "":
			lines = append(lines, part.What+": "+part.Note)
		}
	}
	if sound {
		lines = append(lines, "the service runs, starts at boot, and works for this factory")
	}
	if s.Serves == factory.ByHand {
		lines = append(lines, byHand)
	}
	return lines
}
