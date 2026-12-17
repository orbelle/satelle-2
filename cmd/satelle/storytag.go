package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const storyTagUse = "usage: satelle story tag ITEM [--add TAG...] [--rm TAG...] (role orchestrator or operator, outside a lease)"

func storyTagArgs(args []string) (item string, add, rm []string, err error) {
	var into *[]string
	for _, a := range args {
		switch {
		case a == "--add" || a == "-add":
			into = &add
		case a == "--rm" || a == "-rm":
			into = &rm
		case strings.HasPrefix(a, "--add="):
			add, into = append(add, strings.TrimPrefix(a, "--add=")), nil
		case strings.HasPrefix(a, "--rm="):
			rm, into = append(rm, strings.TrimPrefix(a, "--rm=")), nil
		case strings.HasPrefix(a, "-"):
			return "", nil, nil, errors.New(storyTagUse)
		case into != nil:
			*into = append(*into, a)
		case item == "":
			item = a
		default:
			return "", nil, nil, errors.New(storyTagUse)
		}
	}
	if item == "" || len(add) == 0 && len(rm) == 0 {
		return "", nil, nil, errors.New(storyTagUse)
	}
	return item, add, rm, nil
}

func storyTag(args []string, g globals) error {
	item, add, rm, err := storyTagArgs(args)
	if err != nil {
		return err
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("story tag runs outside a lease (role orchestrator or operator); SATELLE_ITEM is set, so this session works an item, and a session does not reorder the queue"))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	it, err := f.TagStory(actor, item, add, rm)
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s tagged by %s: %s\n", item, actor, dash(strings.Join(it.Tags, ",")))
	return nil
}
