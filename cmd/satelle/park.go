package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func parkCommand(name string, args []string, g globals) error {
	use := "usage: satelle " + name + " ITEM [--why TEXT]"
	if name == "resume" {
		use = "usage: satelle resume ITEM --why REASON"
	}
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
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	switch name {
	case "park":
		err = f.Park(actor, item, why)
	case "unpark":
		err = f.Unpark(actor, item, why)
	default:
		err = f.Resume(actor, item, why)
	}
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s %s by %s\n", item, map[string]string{"park": "parked", "unpark": "unparked", "resume": "resumed"}[name], actor)
	return nil
}
