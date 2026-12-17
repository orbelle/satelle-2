package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func parkCommand(name string, args []string, g globals) error {
	use := "usage: satelle " + name + " ITEM [--why TEXT]"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(fmt.Errorf("%s runs outside a lease (a person, or role orchestrator); SATELLE_ITEM is set, so this session works an item", name))
	}
	var item, why string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--why" || args[i] == "-why":
			if why != "" || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			why = args[i]
		case strings.HasPrefix(args[i], "-") || item != "":
			return errors.New(use)
		default:
			item = args[i]
		}
	}
	if item == "" {
		return errors.New(use)
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	var r factory.Result
	if name == "park" {
		err = f.Park(actor, item, why)
	} else {
		r, err = f.UnparkItem(actor, item, why)
	}
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s %sed by %s\n", item, name, actor)
	printInboxOutcome(r.Item)
	if r.Item != nil && r.Item.Station != "" {
		fmt.Printf("%s placed at %s\n", item, r.Item.Station)
		runLocalIntake(context.Background(), f, project, item)
	}
	return nil
}
