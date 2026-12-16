package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

func doctorCommand(args []string, g globals) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	var probes []string
	flags.Func("command", "also evaluate this sample argv (repeatable; never executed)", func(s string) error { probes = append(probes, s); return nil })
	agents := flags.Bool("agents", false, "check that every agent in agents.toml can run as configured on this host")
	live := flags.Bool("live", false, "with --agents, launch each agent in use once with a tiny prompt (implies --agents)")
	timeout := flags.Duration("timeout", agentcheck.DefaultTimeout, "bound on each --live launch")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *timeout <= 0 {
		return errors.New("usage: satelle doctor [--command ARGV]... | satelle doctor --agents [--live] [--timeout D]")
	}
	*agents = *agents || *live
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("doctor needs a project repository")
	}
	repo, err := filepath.Abs(filepath.Dir(project))
	if err != nil {
		return err
	}
	opts := installOptions(repo)
	s, err := replica.Snapshot(dir)
	if err != nil {
		return err
	}
	if applied := s.Policy; applied != nil {
		opts.Policy, err = policy.Load(repo, applied.Revision)
		if err != nil {
			return err
		}
		for _, tip := range policy.MainTips(repo, applied.Branch) {
			if tip != applied.Revision {
				fmt.Printf("drift: %s tip %s differs from applied policy %s\n", applied.Branch, tip, applied.Revision)
			}
		}
	}
	if *agents {
		if opts.Policy == nil {
			return errors.New("doctor --agents needs an applied policy: no agents are declared until one is applied")
		}
		return doctorAgents(os.Stdout, repo, opts.Policy, *live, *timeout)
	}
	return hook.Doctor(os.Stdout, opts, probes)
}
