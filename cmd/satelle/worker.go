package main

import (
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/host"
)

func (c call) startWorker() error {
	s := host.Start{Server: os.Getenv("SATELLE_SERVER"), Key: c.key, From: os.Getenv("SATELLE_FACTORY_URL"), Root: os.Getenv("SATELLE_FACTORY")}
	var unset []string
	for name, value := range map[string]string{"SATELLE_SERVER": s.Server, signInKey: s.Key, "SATELLE_FACTORY_URL": s.From, "SATELLE_FACTORY": s.Root} {
		if value == "" {
			unset = append(unset, name)
		}
	}
	if len(unset) != 0 {
		slices.Sort(unset)
		return fmt.Errorf("a worker cannot start: set %s", strings.Join(unset, ", "))
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if err := s.Prepare(c.ctx, logged); err != nil {
		if c.ctx.Err() != nil {
			return nil
		}
		return err
	}
	if err := os.Chdir(s.Root); err != nil {
		return err
	}
	signal.Reset(ends...)
	if c.ctx.Err() != nil {
		return nil
	}
	return syscall.Exec(program, []string{program, "serve"}, os.Environ())
}

func (c call) starting(s host.Starting) error {
	if c.json {
		return c.encode(s)
	}
	c.say("this machine still starts: %s", s.Step)
	if s.Fault != "" {
		c.say("that failed, and is tried again: %s", s.Fault)
	}
	return nil
}

func (c call) worker(here string) error {
	if slices.Equal(c.args, []string{"--here"}) {
		if err := ofMachine(here, "worker"); err != nil {
			return err
		}
		return host.BecomeWorker(c.ctx, os.Stdin, c.step)
	}
	if slices.Equal(c.args, []string{"--start"}) {
		if err := ofMachine(here, "worker"); err != nil {
			return err
		}
		return c.startWorker()
	}
	trust := slices.Contains(c.args, "--trust")
	args := slices.DeleteFunc(slices.Clone(c.args), func(a string) bool { return a == "--trust" })
	if len(args) != 1 {
		return errUsage
	}
	root, err := host.Find(here)
	if err != nil {
		return err
	}
	f, err := host.Open(root)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := c.who(f, "worker"); err != nil {
		return err
	}
	return f.MakeWorker(c.ctx, host.Remote{Machine: args[0], Trust: trust, Version: Version, Line: version(), Released: Build == released,
		In: os.Stdin, Out: c.out, Say: c.step})
}

func (c call) step(s host.Step) {
	switch {
	case s.Fault != "":
		c.say("fault  %s: %s\n       fix: %s", s.What, s.Fault, s.Fix)
	case s.Asks:
		c.say("asks   %s: %s", s.What, s.Said)
	case s.Did:
		c.say("did    %s: %s", s.What, s.Said)
	default:
		c.say("ok     %s: %s", s.What, s.Said)
	}
}
