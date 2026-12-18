package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

const storyConfirmUse = "usage: satelle story confirm ITEM (role orchestrator, operator or owner, outside a lease)"

func storyConfirm(ctx context.Context, args []string, g globals) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New(storyConfirmUse)
	}
	item := args[0]
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("story confirm runs outside a lease (role orchestrator, operator or owner); SATELLE_ITEM is set, so this session works an item, and a session does not schedule work"))
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	r, err := f.ConfirmStory(actor, item)
	if err != nil {
		return refused(err)
	}
	where := "waits in the inbox"
	switch it := r.Item; {
	case it == nil:
	case it.Station != "":
		where = "queued at " + it.Station
	case it.InboxState() != "":
		where = "waits in the inbox (" + it.InboxState() + ")"
	}
	fmt.Printf("%s confirmed by %s: %s\n", item, actor, where)
	printInboxOutcome(r.Item)
	if r.Item != nil && r.Item.Station != "" {
		runLocalIntake(ctx, f, project, item)
	}
	return nil
}
