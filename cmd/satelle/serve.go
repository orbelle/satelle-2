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
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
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
	adopt := fs.Bool("adopt-existing", false, "on a ledger never driven before, work the items already placed instead of parking them")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *every <= 0 || *tick <= 0 {
		return errors.New("usage: satelle serve [--once] [--interval 5s] [--tick 100s] [--adopt-existing]")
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
	if local, err := policy.LoadLocal(control); err == nil && local.Hub != "" {
		return serveJoined(ctx, dir, control, *once, *every, *tick)
	}
	f, err := factory.Open(dir)
	if err != nil {
		return err
	}
	f.Origin = localOrigin()
	// The first serve on a ledger never driven leaves the items already
	// placed alone (parked) unless told to adopt them (x01 D9).
	parked, err := f.EnableDriver(*adopt)
	if err != nil {
		return err
	}
	for _, id := range parked {
		fmt.Printf("%s parked: placed before satelle serve was first enabled (satelle unpark %s lets serve work it)\n", id, id)
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	d := &driver.Driver{Factory: f, Control: control, Bin: bin, Origin: gitOrigin(control),
		Log: os.Stdout, Tick: *tick, Build: buildInfo()}
	if !*once {
		// [driver] reload decides, between sweeps, whether this process
		// re-executes itself from bin with its original argv and environment.
		if d.Reload, err = driver.NewReloader(bin, os.Args, os.Environ()); err != nil {
			fmt.Printf("satelle serve: self-reload is unavailable: %v\n", err)
		}
	}
	d.Train = &driver.Train{Ledger: f, Actor: "satelle", Control: control, Log: os.Stdout, Tick: *tick}
	if *once {
		err := d.Sweep(ctx)
		d.Wait()
		return err
	}
	fmt.Printf("satelle serve: driving %s every %s (interrupt to stop; sessions keep running and their leases lapse)\n", control, *every)
	return d.Serve(ctx, *every)
}

// serveJoined is satelle serve on a machine joined to another host's hub:
// it drives the trains (SPEC 14) as its token's principal, which
// needs role driver; every lock, claim and step is a hub command, so one
// machine holds a member's candidate at a time. Agent stations are
// dispatched by the hub host's serve.
func serveJoined(ctx context.Context, dir, control string, once bool, every, tick time.Duration) error {
	store, err := replica.Open(dir)
	if err != nil {
		return err
	}
	store.Origin = localOrigin()
	if store.Local != nil {
		return errors.New("hub.local.toml names a hub but this runtime is not a joined replica; run satelle join")
	}
	t := &driver.Train{Ledger: store, Actor: store.Principal, Control: control, Log: os.Stdout, Tick: tick}
	if once {
		return t.Sweep(ctx)
	}
	fmt.Printf("satelle serve: joined as %s; driving trains of %s every %s (agent stations are the hub host's)\n", store.Principal, control, every)
	for {
		if err := t.Sweep(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(os.Stdout, "train: %v\n", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}
