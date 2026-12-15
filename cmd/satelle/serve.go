package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

// serveCommand is satelle serve (SPEC 8.1, stage 7): the driver on this
// host. It sweeps the ledger every interval: dispatches agent stations to
// sessions it launches, runs the gates of what they present, hands judge
// and approval stations to the judge, and settles lapsed leases. --once
// makes one sweep and waits for the sessions it started.
func serveCommand(ctx context.Context, args []string, g globals) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	once := fs.Bool("once", false, "one sweep, then wait for the sessions it started")
	every := fs.Duration("interval", 5*time.Second, "time between sweeps")
	tick := fs.Duration("tick", factory.LeaseSeconds*time.Second/3, "how often a live session's lease is renewed and a launcher's session probed")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *every <= 0 || *tick <= 0 {
		return errors.New("usage: satelle serve [--once] [--interval 5s] [--tick 100s]")
	}
	if *tick >= factory.LeaseSeconds*time.Second/2 {
		// A lease renewed less often than twice per term lapses under a
		// live session.
		return fmt.Errorf("--tick %s must be below half the lease (%s)", *tick, factory.LeaseSeconds*time.Second/2)
	}
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return refused(fmt.Errorf("serve is the driver, not an agent's act; SATELLE_ITEM=%s says this runs under an item's lease", item))
	}
	dir, _, control, err := controlRepo(g, "serve")
	if err != nil {
		return err
	}
	f, err := factory.Open(dir)
	if err != nil {
		return err
	}
	f.Origin = localOrigin()
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	d := &driver.Driver{Factory: f, Control: control, Judge: driver.NotBuilt{}, Bin: bin, Origin: gitOrigin(control),
		Log: os.Stdout, Tick: *tick}
	if *once {
		err := d.Sweep(ctx)
		d.Wait()
		return err
	}
	fmt.Printf("satelle serve: driving %s every %s (interrupt to stop; sessions keep running and their leases lapse)\n", control, *every)
	return d.Serve(ctx, *every)
}
