package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func returnCommand(args []string, g globals) error {
	const use = "usage: satelle return ITEM --why REASON"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("return runs outside a lease (role orchestrator or owner); SATELLE_ITEM is set, so this session works an item"))
	}
	var item, why string
	whySet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, inline := strings.Cut(arg, "=")
		if strings.TrimLeft(name, "-") == "to" && strings.HasPrefix(arg, "-") {
			return refused(errors.New("a return names no station: the item goes back by its station's declared return"))
		}
		if strings.TrimLeft(name, "-") == "why" && strings.HasPrefix(arg, "-") {
			if !inline {
				if i+1 >= len(args) {
					return errors.New(use)
				}
				i++
				value = args[i]
			}
			why, whySet = value, true
			continue
		}
		if strings.HasPrefix(arg, "-") || item != "" {
			return errors.New(use)
		}
		item = arg
	}
	if item == "" {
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
	if err := f.Return(actor, item, why); err != nil {
		return refused(err)
	}
	if s, err = f.Snapshot(); err != nil {
		return err
	}
	to := ""
	if it := s.Items[item]; it != nil {
		to = it.Station
	}
	fmt.Printf("%s returned from %s to %s by %s (no round spent): %s\n", item, from, to, actor, strings.TrimSpace(why))
	return nil
}
