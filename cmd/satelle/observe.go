package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/observe"
)

func classifyCommand(args []string, g globals) error {
	const usage = "usage: satelle classify EVENT (tp|fp)"
	if len(args) != 2 || args[1] != "tp" && args[1] != "fp" {
		return errors.New(usage)
	}
	seq, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil {
		return errors.New(usage)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if s.Authority[actor].Person {
			return refused(errors.New("cannot classify as a person under an item lease"))
		}
	}
	if err := f.Classify(actor, seq, args[1]); err != nil {
		return refused(err)
	}
	fmt.Printf("event %d classified %s by %s\n", seq, args[1], actor)
	return nil
}

func printObserve(s *factory.State, subject string, asJSON bool) error {
	groups := observe.Report(s.Events, subject)
	if asJSON {
		return printJSON(groups)
	}
	if len(groups) == 0 {
		fmt.Println("No observed checks.")
	}
	for _, g := range groups {
		if g.Gate != "" {
			fmt.Printf("gate %s", g.Gate)
		} else {
			fmt.Printf("hook %s/%s", g.Harness, g.Rule)
		}
		fmt.Printf(": %d runs, %d would_refuse\n", len(g.Runs), len(g.Refusals))
		for _, r := range g.Runs {
			fmt.Printf("  run %d %s %s\n", r.Event, r.Subject, r.Result)
		}
		for _, r := range g.Refusals {
			fmt.Printf("  would_refuse %d %s %s %s %s\n", r.Event, r.Subject, r.Class, r.Action, r.Return)
		}
	}
	return nil
}
