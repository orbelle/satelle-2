package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/worktree"
)

func attachCommand(args []string, g globals) error {
	if len(args) != 2 {
		return errors.New("usage: satelle attach NAME FILE (FILE - reads standard input; attaches a record to the station the lease is at)")
	}
	name, file := args[0], args[1]
	if !factory.ValidRecordName(name) {
		return refused(fmt.Errorf("record name %q is not a lowercase name of letters, digits and hyphens", name))
	}
	x, err := findLease(g, "attach")
	if err != nil {
		return err
	}
	if err := x.state.CheckCachedLease(x.actor, x.lease.Item, x.lease.Epoch, time.Now()); err != nil {
		return refused(err)
	}
	in := io.Reader(os.Stdin)
	if file != "-" {
		fh, err := os.Open(file)
		if err != nil {
			return err
		}
		defer fh.Close()
		in = fh
	}
	body, err := io.ReadAll(io.LimitReader(in, hub.MaxBlob+1))
	if err != nil {
		return err
	}
	switch {
	case len(body) > hub.MaxBlob:
		return refused(fmt.Errorf("record %s is larger than %d bytes", name, hub.MaxBlob))
	case len(strings.TrimSpace(string(body))) == 0:
		return refused(fmt.Errorf("record %s is empty", name))
	}
	sum, err := x.f.PutBlob(body)
	if err != nil {
		return err
	}
	r, err := x.f.Attach(x.actor, x.item.ID, x.lease.Epoch, name, sum)
	if err != nil {
		return refused(err)
	}
	fmt.Printf("attached %s to %s at %s (%d bytes, %s); satelle done presents it\n", r.Name, x.item.ID, r.Station, len(body), r.SHA256)
	return nil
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
