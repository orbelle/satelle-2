package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/worktree"
)

const attachUsage = "usage: satelle attach NAME --file F (stores F, or standard input for -, as the record NAME of this story, sealed by its sha256)"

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
	body, err := readRecordBody(*file)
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

func readRecordBody(file string) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(file)
}

func doneRecords(x *leased) error {
	p, err := x.f.Present(x.actor, x.item.ID, x.lease.Epoch, "")
	if err != nil {
		return refused(err)
	}
	var names []string
	for _, r := range x.state.Attached(x.item.ID, p.Station, p.Epoch) {
		names = append(names, r.Name)
	}
	_ = worktree.Remove(filepath.Join(x.lease.Project, "runtime"), x.item.ID, x.lease.Epoch)
	fmt.Printf("presented %s with records %s and no revision (station %s, read at %s, policy %s); the lease is released and the session may end: the driver runs the gates\n",
		x.item.ID, strings.Join(names, ", "), p.Station, shortRev(p.Base), shortRev(p.Policy))
	return nil
}
