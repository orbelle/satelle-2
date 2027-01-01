package main

import (
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	typeOfMachine = "SATELLE_MACHINE_TYPE"
	mostOfMachine = "SATELLE_MAX_STORIES"
	tagsOfMachine = "SATELLE_MACHINE_TAGS"
)

func storiesAtStart(said string) (int, error) {
	if said == "" {
		return 0, nil
	}
	plain, ok := engine.RunningStories.Plain(said)
	if !ok {
		return 0, fmt.Errorf("a worker cannot start: %s is %q, and it can only be %s, or empty", mostOfMachine, said, engine.RunningStories.Says)
	}
	return strconv.Atoi(plain)
}

func tagsAtStart(said string) ([]string, error) {
	if said == "" {
		return nil, nil
	}
	tags, ok := engine.MachineTags(said)
	if !ok {
		return nil, fmt.Errorf("a worker cannot start: %s is %q, and it can only be %s, or empty", tagsOfMachine, said, engine.RunningTagged.Says)
	}
	return tags, nil
}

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
	if s, err := host.GivenFactories(c.environment); err != nil {
		return err
	} else if s != nil {
		return c.startSeveral(s)
	}
	if _, set := os.LookupEnv("SATELLE_DOES"); set {
		return fmt.Errorf("a worker cannot start: SATELLE_DOES is not read any more, and %s takes its place: name %s among its roles for a machine that leads", host.CanRunAtStart, staff.Lead)
	}
	machineType := os.Getenv(typeOfMachine)
	if _, known := engine.MachineType(machineType); !known {
		return fmt.Errorf("a worker cannot start: %s is %q, and it can only be %s, %s, off or empty", typeOfMachine, machineType, engine.Server, engine.Balanced)
	}
	tags, err := tagsAtStart(os.Getenv(tagsOfMachine))
	if err != nil {
		return err
	}
	most, err := storiesAtStart(os.Getenv(mostOfMachine))
	if err != nil {
		return err
	}
	canRun, err := rolesAtStart(os.Getenv(host.CanRunAtStart))
	if err != nil {
		return err
	}
	if port := os.Getenv(healthPort); port != "" {
		return c.answersWhile(port)
	}
	if slices.Contains(canRun, staff.Orchestrator) {
		logged(host.CanRunAtStart + ": " + staff.LeadNow)
	}
	if machineType == engine.Dedicated {
		logged(typeOfMachine + ": " + engine.NowServer)
	}
	s := host.Start{Server: os.Getenv("SATELLE_SERVER"), Key: c.key, From: os.Getenv("SATELLE_FACTORY_URL"), Root: os.Getenv("SATELLE_FACTORY"), Type: machineType, Tags: tags, MaxStories: most, CanRun: canRun}
	needs := map[string]string{"SATELLE_SERVER": s.Server, "SATELLE_FACTORY_URL": s.From, "SATELLE_FACTORY": s.Root}
	var lacks []string
	if s.Key == "" {
		lacks = append(lacks, "it needs a key in "+signInKey)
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
	return host.Become(program, []string{program, "serve"}, os.Environ())
}

func (c call) startSeveral(s *host.Several) error {
	if port := os.Getenv(healthPort); port != "" {
		at, err := listens(port)
		if err != nil {
			return err
		}
		defer at.Close()
		defer answersAt(at, severalAnswers{c.ctx, s}).Close()
	}
	if err := s.Prepare(); err != nil {
		return fmt.Errorf("a worker cannot start: %w", err)
	}
	s.Work(c.ctx, logged, os.Stderr)
	return nil
}

func (c call) inFactory(number string, args []string) error {
	s, err := host.GivenFactories(c.environment)
	if err != nil {
		return err
	}
	if s == nil {
		return fmt.Errorf("no factory %s is given here", number)
	}
	cmd, err := s.In(c.ctx, number, args)
	if err != nil {
		return err
	}
	err = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code > 0 {
		return endedThere(code)
	}
	return err
}

func (c call) severalStatus(s *host.Several) error {
	all, err := s.States()
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(all)
	}
	for _, state := range all {
		c.say("%s", state)
	}
	return nil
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

func (c call) preparing(p host.StateMaking) error {
	if c.json {
		return c.encode(p)
	}
	c.say("this machine makes its state for %s: %s", p.Next, eventsRead(p.Done, p.All))
	if p.Fault != "" {
		c.say("that failed, and is tried again: %s", p.Fault)
	}
	c.say("serve goes on as %s and hands out work meanwhile", p.Serves)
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
	if len(c.args) > 2 && c.args[0] == "--in" {
		if err := ofMachine(here, "worker"); err != nil {
			return err
		}
		return c.inFactory(c.args[1], c.args[2:])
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
	f.Tells(warned)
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
