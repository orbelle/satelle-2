package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/factory"
)

const attachUsage = "usage: satelle attach NAME --file F (stores F as the record NAME of this story, sealed by its sha256)"

func attachCommand(args []string, g globals) error {
	if len(args) == 0 {
		return errors.New(attachUsage)
	}
	name := args[0]
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	file := flags.String("file", "", "the record's body")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *file == "" {
		return errors.New(attachUsage)
	}
	if !factory.ValidRecordName(name) {
		return fmt.Errorf("record name %q: a name is lower case letters, digits and hyphens, starting with a letter", name)
	}
	body, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	x, err := findLease(g, "attach")
	if err != nil {
		return err
	}
	rec, err := x.f.AttachRecord(x.actor, x.item.ID, x.lease.Epoch, name, body)
	if err != nil {
		return refused(err)
	}
	fmt.Printf("attached record %s to %s at station %s, round %d: %s (%d bytes)\n", rec.Name, x.item.ID, rec.Station, rec.Round, rec.SHA256, rec.Size)
	return nil
}
