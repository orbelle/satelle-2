package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const breakGlassUse = "usage: satelle breakglass open --why REASON --for DURATION | satelle breakglass close | satelle breakglass show (a person with role owner, never an agent session)"

func breakGlassCommand(args []string, g globals) error {
	if len(args) == 0 {
		return errors.New(breakGlassUse)
	}
	sub, rest := args[0], args[1:]
	flags := flag.NewFlagSet("breakglass", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	why := flags.String("why", "", "")
	span := flags.Duration("for", 0, "")
	if err := flags.Parse(rest); err != nil || flags.NArg() != 0 {
		return errors.New(breakGlassUse)
	}
	switch sub {
	case "open":
		if strings.TrimSpace(*why) == "" || *span <= 0 {
			return refused(errors.New("--why REASON and --for DURATION are required: the ledger records who opened it, why and until when; " + breakGlassUse))
		}
	case "close":
		if *why != "" || *span != 0 {
			return errors.New(breakGlassUse)
		}
	case "show":
		return breakGlassShow(g)
	default:
		return errors.New(breakGlassUse)
	}
	if err := personAct("satelle breakglass "+sub, ownerPerson); err != nil {
		return err
	}
	if err := personOnly("breakglass " + sub); err != nil {
		return err
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	var b factory.BreakGlass
	if sub == "open" {
		b, err = f.OpenBreakGlass(actor, *why, *span)
	} else {
		b, err = f.CloseBreakGlass(actor)
	}
	if err != nil {
		return refused(err)
	}
	if sub == "close" {
		fmt.Printf("break-glass %s closed by %s at %s; hooks refuse out-of-scope acts again\n", b.ID, actor, b.Closed)
		return nil
	}
	fmt.Println(b.Line())
	return nil
}

func breakGlassShow(g globals) error {
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, err := openStore(dir)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	if b := s.BreakGlassAt(time.Now()); b != nil {
		fmt.Println(b.Line())
		return nil
	}
	fmt.Println("no break-glass is open")
	return nil
}
