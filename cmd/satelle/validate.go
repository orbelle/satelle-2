package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func validateCommand(args []string) error {
	flags := flag.NewFlagSet("validate", flag.ContinueOnError)
	rev := flags.String("rev", "", "Git commit or ref (default: working tree)")
	plan := flags.Bool("plan", false, "show each station's scope, commands, permissions and gates")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || flag.NFlag() != 0 {
		return errors.New("usage: satelle validate [--rev REV] [--plan]")
	}
	repo, err := os.Getwd()
	if err != nil {
		return err
	}
	project, err := findProject(repo)
	if err != nil {
		return err
	}
	// A first policy can exist only on the branch under inspection.
	var auth kernel.Authority
	if project != "" {
		repo = filepath.Dir(project)
		state, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
		if err == nil {
			auth = state.Authority
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if *rev == "" {
		return errors.New("no .satelle project found")
	}
	p, ds, err := policy.Validate(repo, *rev, auth)
	for _, d := range ds.Warnings() {
		fmt.Println(d)
	}
	if err != nil {
		var d kernel.Diagnostic
		if ds.HasErrors() || errors.As(err, &d) {
			return fmt.Errorf("%w: %w", errAgentStopped, err)
		}
		return err
	}
	if *plan {
		printPlan(p)
	}
	if auth == nil && len(p.Workflows) != 0 {
		fmt.Println("No local hub grants available; principal roles not checked.")
	}
	fmt.Printf("valid: %d workflows, %d advisories\n", len(p.Workflows), len(ds.Warnings()))
	return nil
}

func printPlan(p *policy.Policy) {
	for _, name := range slices.Sorted(maps.Keys(p.Workflows)) {
		f := p.Workflows[name]
		for _, station := range slices.Sorted(maps.Keys(f.Stations)) {
			s := f.Stations[station]
			mode := kernel.EffectiveMode(p.Mode, f.Mode, s.Mode)
			harness, permission := "driver", "n/a"
			if s.Agent != "" {
				a := p.Agents[s.Agent]
				harness, permission = a.Harness, permissionMode(a.Launch)
			}
			var gates []string
			for _, key := range s.Gates {
				gates = append(gates, key+":"+string(kernel.EffectiveMode(mode, p.Gates[key].Mode)))
			}
			fmt.Printf("%s/%s mode=%s harness=%s permission-mode=%s scope.write=%q scope.deny=%q commands=%q command=%q gates=%q\n",
				name, station, mode, harness, permission, s.Scope.Write, s.Scope.Deny, s.Commands, s.Command, gates)
		}
	}
}

func permissionMode(argv []string) string {
	for i, arg := range argv {
		if arg == "--permission-mode" && i+1 < len(argv) {
			return argv[i+1]
		}
		if value, ok := strings.CutPrefix(arg, "--permission-mode="); ok {
			return value
		}
	}
	return "default"
}
