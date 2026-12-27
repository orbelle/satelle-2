package main

import (
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/staff"
)

const typeOfMachine = "SATELLE_MACHINE_TYPE"

func rolesAtStart(said string) (roles []string, err error) {
	for name := range strings.SplitSeq(said, ",") {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(roles, name) {
			roles = append(roles, name)
		}
	}
	if said != "" && len(roles) == 0 {
		return nil, fmt.Errorf("a worker cannot start: %s is %q, which names no role", host.CanRunAtStart, said)
	}
	return roles, nil
}

func (c call) startWorker() error {
	machineType := os.Getenv(typeOfMachine)
	if of, known := engine.MachineType(machineType); !known {
		return fmt.Errorf("a worker cannot start: %s is %q, and it can only be %s, %s, off or empty", typeOfMachine, machineType, engine.Dedicated, engine.Balanced)
	} else if machineType != "" {
		machineType = of
	}
	canRun, err := rolesAtStart(os.Getenv(host.CanRunAtStart))
	if err != nil {
		return err
	}
	if port := os.Getenv(healthPort); port != "" {
		return c.answersWhile(port)
	}
	host.Withhold("SATELLE_AGENT_SIGNIN_PASS")
	s := host.Start{Server: os.Getenv("SATELLE_SERVER"), Key: c.key, Remote: os.Getenv("SATELLE_REMOTE"), From: os.Getenv("SATELLE_FACTORY_URL"), Root: os.Getenv("SATELLE_FACTORY"), Type: machineType, CanRun: canRun}
	switch does := os.Getenv("SATELLE_DOES"); does {
	case "":
	case staff.Lead:
		if s.Lead = true; s.Key == "" {
			return fmt.Errorf("a worker cannot start: a pass signs in only for work and cannot lead, so SATELLE_DOES=%s needs %s", does, signInKey)
		}
	default:
		return fmt.Errorf("a worker cannot start: SATELLE_DOES is %q, and it can only be %s", does, staff.Lead)
	}
	needs := map[string]string{"SATELLE_SERVER": s.Server, "SATELLE_FACTORY_URL": s.From, "SATELLE_FACTORY": s.Root}
	var lacks []string
	if s.Key == "" {
		var err error
		if s.Pass, err = host.ReadPass(c.ctx, os.Stdin); c.ctx.Err() != nil {
			return nil
		} else if err != nil {
			return fmt.Errorf("a worker cannot start: the pass on the standard input cannot be read: %w", err)
		}
		if s.Pass == "" {
			lacks = append(lacks, "neither "+signInKey+" nor a pass on the standard input was given")
		} else {
			needs["SATELLE_REMOTE"] = s.Remote
		}
	}
	var unset []string
	for name, value := range needs {
		if value == "" {
			unset = append(unset, name)
		}
	}
	if len(unset) != 0 {
		slices.Sort(unset)
		lacks = append(lacks, "set "+strings.Join(unset, ", "))
	}
	if len(lacks) != 0 {
		return fmt.Errorf("a worker cannot start: %s", strings.Join(lacks, "; "))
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
	trust, tools := slices.Contains(c.args, "--trust"), slices.Contains(c.args, "--tools")
	args := slices.DeleteFunc(slices.Clone(c.args), func(a string) bool { return a == "--trust" || a == "--tools" })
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
	return f.MakeWorker(c.ctx, host.Remote{Machine: args[0], Trust: trust, Tools: tools, Version: Version, Line: version(), Released: Build == released,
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
