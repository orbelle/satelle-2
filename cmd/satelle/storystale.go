package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

const storyStaleUse = "usage: satelle story stale keep|archive --why REASON ID... (the owner, outside a lease: keep restarts each unstarted story's stale age, archive cancels each)"

func storyStale(args []string, g globals) error {
	if len(args) == 0 || (args[0] != factory.StaleKeep && args[0] != factory.StaleArchive) {
		return errors.New(storyStaleUse)
	}
	flags := flag.NewFlagSet("story stale", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	why := flags.String("why", "", "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() == 0 {
		return errors.New(storyStaleUse)
	}
	if strings.TrimSpace(*why) == "" {
		return refused(errors.New("--why REASON is required: the ledger records why; " + storyStaleUse))
	}
	if err := personOnly("story stale"); err != nil {
		return err
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	out, err := f.SettleStale(actor, factory.StaleSettle{Answer: args[0], IDs: flags.Args(), Why: *why})
	if err != nil {
		return refused(err)
	}
	verb := map[string]string{factory.StaleKeep: "kept", factory.StaleArchive: "archived"}[args[0]]
	fmt.Printf("%s %s (recorded by %s)\n", strings.Join(out.Settled, ", "), verb, actor)
	if len(out.Skipped) > 0 {
		fmt.Printf("skipped, no longer waiting unstarted: %s\n", strings.Join(out.Skipped, ", "))
	}
	return nil
}
