package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// returnCommand is satelle return ITEM --to STATION --why REASON: a person
// with role owner moves an active, unleased item back to an earlier station
// of its workflow's route, spending no rework round (factory.Return). It is
// a person's act, never a session's: with SATELLE_ITEM set it is refused.
func returnCommand(args []string, g globals) error {
	const use = "usage: satelle return ITEM --to STATION --why REASON"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("return is an owner's act; SATELLE_ITEM is set, so this is not an operator"))
	}
	var item, to, why string
	var hasTo, hasWhy bool
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--to" || a == "-to":
			if hasTo || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			to, hasTo = args[i], true
		case a == "--why" || a == "-why":
			if hasWhy || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			why, hasWhy = args[i], true
		case strings.HasPrefix(a, "-") || item != "":
			return errors.New(use)
		default:
			item = a
		}
	}
	if item == "" || to == "" {
		return errors.New(use)
	}
	if strings.TrimSpace(why) == "" {
		return refused(errors.New("a return says why: --why REASON"))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if err := f.Return(actor, item, to, why); err != nil {
		return refused(err)
	}
	fmt.Printf("%s returned to %s by %s: %s\n", item, to, actor, strings.TrimSpace(why))
	return nil
}
