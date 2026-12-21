package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func retryCommand(args []string, g globals) error {
	const use = "usage: satelle retry ITEM --why REASON"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("retry runs outside a lease (role orchestrator, or a person with role operator or owner); SATELLE_ITEM is set, so this session works an item"))
	}
	var item, why string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, inline := strings.Cut(arg, "=")
		if strings.HasPrefix(arg, "-") && strings.TrimLeft(name, "-") == "why" {
			if !inline {
				if i+1 >= len(args) {
					return errors.New(use)
				}
				i++
				value = args[i]
			}
			why = value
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
	if strings.TrimSpace(why) == "" {
		return refused(errors.New("a retry names why: --why REASON"))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	r, err := f.Retry(actor, item, why)
	if err != nil {
		return refused(err)
	}
	hosts := make([]string, len(r.Cleared))
	for i, c := range r.Cleared {
		hosts[i] = c.Host
	}
	fmt.Printf("%s offered again at %s to every host by %s (returns cleared: %s): %s\n", item, r.Station, actor, strings.Join(hosts, ", "), r.Why)
	return nil
}
