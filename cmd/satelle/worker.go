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

func (c call) worker() error {
	if len(c.args) != 0 {
		return errUsage
	}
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
