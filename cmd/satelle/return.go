package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func returnCommand(args []string, g globals) error {
	const use = "usage: satelle return ITEM --to STATION --why REASON"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("return runs outside a lease (role orchestrator or owner); SATELLE_ITEM is set, so this session works an item"))
	}
	var item, to, why string
	whySet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, inline := strings.Cut(arg, "=")
		switch strings.TrimLeft(name, "-") {
		case "to", "why":
			if !strings.HasPrefix(arg, "-") {
				break
			}
			if !inline {
				if i+1 >= len(args) {
					return errors.New(use)
				}
				i++
				value = args[i]
			}
			if strings.TrimLeft(name, "-") == "to" {
				to = value
			} else {
				why, whySet = value, true
			}
			continue
		}
		if strings.HasPrefix(arg, "-") || item != "" {
			return errors.New(use)
		}
		item = arg
	}
	if item == "" || to == "" {
		return errors.New(use)
	}
	if !whySet || strings.TrimSpace(why) == "" {
		return refused(errors.New("a return names why: --why REASON"))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	from := ""
	if it := s.Items[item]; it != nil {
		from = it.Station
	}
	if err := f.Return(actor, item, to, why); err != nil {
		return refused(err)
	}
	fmt.Printf("%s returned from %s to %s by %s (no round spent): %s\n", item, from, to, actor, strings.TrimSpace(why))
	return nil
}
