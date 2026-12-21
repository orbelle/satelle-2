package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

// serveCommand is satelle serve (SPEC 8.1, stage 7): the driver on this
// host. It sweeps the ledger every interval: dispatches agent stations to
// sessions it launches, runs the gates of what they present, hands judge
// and approval stations to the judge, and settles lapsed leases. --once
// makes one sweep and waits for the sessions it started.
//
// A restarted serve adopts the live sessions of leased items an earlier
// serve on this host left running (driver.Driver.Sweep). Interrupted or
// terminated (SIGINT, SIGTERM), serve hands its live sessions over: it
// starts nothing more, renews each live session's lease once, leaves the
// sessions running for the next serve to adopt, and exits 0. satelle serve
// --drain asks the serve running for this factory (its runtime serve.pid)
// to drain instead: it starts no new work and exits 0 once its sessions,
// reviews and train pass have finished (SIGUSR1).
//
// One serve runs per factory per host (driver.ClaimServe, runtime
// serve.lock): a second serve, with or without --once, is refused before
// its first sweep, naming the running one.
func serveCommand(ctx context.Context, args []string, g globals) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	once := fs.Bool("once", false, "one sweep, then wait for the sessions it started")
	every := fs.Duration("interval", 5*time.Second, "time between sweeps")
	tick := fs.Duration("tick", factory.LeaseSeconds*time.Second/3, "how often a live session's lease is renewed and a launcher's session probed")
	adopt := fs.Bool("adopt-existing", false, "on a ledger never driven before, work the items already placed instead of parking them")
	drain := fs.Bool("drain", false, "ask the satelle serve running for this factory to finish its running work and stop")
	selfTest := fs.Bool("self-test", false, "check this build against the factory read-only (policy, ledger, a dry sweep, the hub's protocol) and exit")
	recovery := fs.String("recovery", "", "run this one story through the recovery workflow on this host, without the hub, while the factory is stopped")
	poll := fs.Duration("recovery-poll", driver.RecoveryPoll, "how often a recovery looks for the owner's merge and for the hub")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *every <= 0 || *tick <= 0 || *poll <= 0 || *drain && *once || *selfTest && (*drain || *once) ||
		*recovery != "" && (*drain || *once || *selfTest) {
		return errors.New("usage: satelle serve [--once] [--interval 5s] [--tick 100s] [--adopt-existing] | satelle serve --drain | satelle serve --self-test | satelle serve --recovery ITEM [--recovery-poll 30s]")
	}
	if *tick >= factory.LeaseSeconds*time.Second/2 {
		// A lease renewed less often than twice per term lapses under a
		// live session.
		return fmt.Errorf("--tick %s must be below half the lease (%s)", *tick, factory.LeaseSeconds*time.Second/2)
	}
	if *selfTest {
		// The install contract runs the staged build's self-test inside a
		// post-land step, under the candidate's SATELLE_ITEM: it only
		// reads, so it is not the driver and runs there.
		dir, _, control, err := controlRepo(g, "serve --self-test")
		if err != nil {
			return err
		}
		return serveSelfTest(ctx, os.Stdout, dir, control)
	}
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return refused(fmt.Errorf("serve is the driver, not an agent's act; SATELLE_ITEM=%s says this runs under an item's lease", item))
	}
	if *recovery != "" {
		if err := personAct("satelle serve --recovery", "the owner, who approved the recovery request"); err != nil {
			return err
		}
		return serveRecovery(ctx, g, *recovery, *poll)
	}
	if !*drain {
		if err := serveBlockersWithoutLedger(g); err != nil {
			return err
		}
	}
	dir, _, control, err := controlRepo(g, "serve")
	if err != nil {
		return err
	}
	if *drain {
		return drainServe(dir)
	}
	if err := serveBlockers(control, dir); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	bin := driver.InstalledPath(exe)
	if err := driver.UseSatelle(control, bin); err != nil {
		return err
	}
	// One serve runs per factory per host: a second one (in a terminal, by
	// an agent, beside a unit) stops here, before its first sweep.
	claim, err := claimServe(dir)
	if err != nil {
		return err
	}
	defer claim.Release()
	host, err := policy.LoadHostSettings(control)
	if err != nil {
		return err
	}
	if err := hostLimitRefused(dir, control, host.Driver); err != nil {
		return err
	}
	if local, err := policy.LoadLocal(control); err == nil && local.Hub != "" {
		return serveJoined(ctx, dir, control, local.HubSettings, host, claim, *once, *tick)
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
	d := &driver.Driver{Factory: f, Control: control, Bin: bin, Origin: gitOrigin(control),
		Log: os.Stdout, Tick: *tick, Build: buildInfo(), AtEpoch: func(n uint64) driver.Ledger { return f.AtDriverEpoch(n) }, Once: *once}
	d.HostDriver = host.Driver
	appliesPending(d, control)
	if !*once {
		selfReload(ctx, d, control, exe, host, claim)
	}
	d.Train = &driver.Train{Ledger: f, Actor: "satelle", Control: control, Log: os.Stdout, Tick: *tick, Bin: bin, Running: running(d, exe)}
	if *once {
		serviceReady(os.Stdout)
		err := d.Sweep(ctx)
		d.Wait()
		d.ReleaseLease()
		return err
	}
	stopDrains, err := drainOnSignal(ctx, dir, d)
	if err != nil {
		return err
	}
	defer stopDrains()
	serviceReady(os.Stdout)
	fmt.Printf("satelle serve: driving %s every %s (adopts the live sessions an earlier serve left; interrupt to stop and hand live sessions over to the next serve; satelle serve --drain to finish running work first)\n", control, *every)
	err = d.Serve(ctx, *every)
	if ctx.Err() != nil {
		fmt.Println("satelle serve: stopping: no new work; live sessions keep running, handed over to the next satelle serve")
	}
	d.Stop(stopGrace)
	d.ReleaseLease()
	return err
}

func selfReload(ctx context.Context, d *driver.Driver, control, exe string, host policy.HostSettings, claim *driver.ServeClaim) {
	d.Hooks = &driver.HookPins{Checkouts: hostCheckouts([]string{control}), Binary: resolvedPath(d.Bin), Version: Version}
	var err error
	if d.Reload, err = driver.NewReloader(exe, os.Args, os.Environ()); err != nil {
		fmt.Printf("satelle serve: self-reload is unavailable: %v\n", err)
	} else {
		d.Reload.Claim = claim
		d.Reload.Admit = func(path, rev string) error { return admitBuild(ctx, control, rev, path) }
	}
	if host.Driver.Update != policy.UpdateRelease {
		return
	}
	switch {
	case !isRelease():
		fmt.Printf("satelle serve: [driver] update = %q is ignored: this satelle (%s) is built from source, and a build from source is never replaced\n", policy.UpdateRelease, Version)
	case d.Reload == nil:
		fmt.Printf("satelle serve: [driver] update = %q is ignored: self-reload is unavailable, so serve could not restart into an update\n", policy.UpdateRelease)
	default:
		every := host.Driver.Every(driver.DefaultUpdateEvery)
		installed := d.Reload.Path
		d.SelfUpdate = &driver.SelfUpdate{Every: every, Update: func(ctx context.Context) (string, string, error) { return driverUpdate(ctx, installed) }}
		fmt.Printf("satelle serve: [driver] update = %q: serve updates itself from the releases at %s between sweeps, looking every %s\n", policy.UpdateRelease, release.Base(), every)
	}
}

func running(d *driver.Driver, exe string) func() string {
	if d.Reload != nil {
		return d.Reload.Running
	}
	return digestNow(exe)
}

func drainOnSignal(ctx context.Context, dir string, d *driver.Driver) (func(), error) {
	drains := make(chan os.Signal, 1)
	signal.Notify(drains, drainSignal)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-drains:
				d.Drain()
			}
		}
	}()
	pidfile := filepath.Join(dir, servePidFile)
	if err := os.WriteFile(pidfile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		signal.Stop(drains)
		close(done)
		return nil, fmt.Errorf("serve pid file: %w", err)
	}
	return func() {
		signal.Stop(drains)
		close(done)
		removeOwnPidFile(pidfile)
	}, nil
}

const (
	// servePidFile, in the factory's runtime, names the running serve's
	// process for satelle serve --drain.
	servePidFile = "serve.pid"
	// drainSignal asks a running serve to drain.
	drainSignal = syscall.SIGUSR1
	// stopGrace bounds how long a stopping serve waits for its hand-over
	// renewals and in-flight ledger writes.
	stopGrace = 30 * time.Second
)

// claimServe takes this host's single-serve claim on the factory whose
// runtime is dir (driver.ClaimServe), or refuses: another serve holds it.
func claimServe(dir string) (*driver.ServeClaim, error) {
	claim, err := driver.ClaimServe(dir)
	var serving *driver.ServingError
	if errors.As(err, &serving) {
		return nil, refused(fmt.Errorf("%w; one satelle serve runs per factory per host, so this one exits before its first sweep, "+
			"and the running serve and its sessions carry on. To restart it, use satelle serve --drain (it finishes its running work "+
			"and exits), or satelle service restart when a unit runs it", serving))
	}
	return claim, err
}

// drainServe is satelle serve --drain: it signals the serve running for
// this factory (its serve.pid) to drain and returns; that serve exits once
// its running work has finished.
func drainServe(dir string) error {
	pidfile := filepath.Join(dir, servePidFile)
	b, err := os.ReadFile(pidfile)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no satelle serve is running for this factory (no %s); nothing to drain", pidfile)
	}
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return fmt.Errorf("%s does not name a process (%q); no satelle serve to drain", pidfile, strings.TrimSpace(string(b)))
	}
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("no satelle serve is running for this factory (process %d named by %s is gone); nothing to drain", pid, pidfile)
	}
	if err := syscall.Kill(pid, drainSignal); err != nil {
		return fmt.Errorf("signal satelle serve (pid %d) to drain: %w", pid, err)
	}
	fmt.Printf("satelle serve (pid %d) is draining: it starts no new work and stops once its running sessions, reviews and train pass finish\n", pid)
	return nil
}

// removeOwnPidFile removes the serve pid file when it still names this
// process (the single-serve claim keeps any other serve from writing it;
// this check is a guard only).
func removeOwnPidFile(pidfile string) {
	if b, err := os.ReadFile(pidfile); err == nil && strings.TrimSpace(string(b)) == strconv.Itoa(os.Getpid()) {
		_ = os.Remove(pidfile)
	}
}

// serveJoined is satelle serve on a machine joined to another host's hub
// (SPEC 22.1 decisions 1 and 2): the driver works through the joined
// replica, so every act it records, every claim and every lease renewal is
// a hub command, and the hub's lock gives each story to one machine. It
// claims as the driver principal of its credential for each agent it
// selects, and each session it launches holds only that lease's
// credential, minted from the driver principal's device grant.
func serveJoined(ctx context.Context, dir, control string, settings policy.HubSettings, host policy.HostSettings, claim *driver.ServeClaim, once bool, tick time.Duration) error {
	store, err := replica.Open(dir)
	if err != nil {
		return err
	}
	store.Origin = localOrigin()
	if strings.Contains(settings.Host, ":") {
		return fmt.Errorf("hub.local.toml: host %q names no host (no colon)", settings.Host)
	}
	store.Origin.Host = cmp.Or(settings.Host, store.Origin.Host)
	if store.Local != nil {
		return errors.New("hub.local.toml names a hub but this runtime is not a joined replica; run satelle join")
	}
	if err := store.Sync(ctx, false); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stdout, "satelle serve: %v\n", err)
	}
	if err := remoteRefusedNow(store, control); err != nil {
		return err
	}
	minter, err := leaseMinter(settings, store.Principal)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	bin := driver.InstalledPath(exe)
	// A busy hub ends the driver's sweep at its first shed; the driver waits
	// the Retry-After itself, so the store does not wait and resend.
	store.NoShedRetry = true
	d := &driver.Driver{Factory: store, Control: control, Bin: bin, Origin: gitOrigin(control), Log: os.Stdout, Tick: tick,
		Build: buildInfo(), Host: store.Origin.Host, Credentials: minter, Pull: func(ctx context.Context) error { return store.Sync(ctx, false) },
		AtEpoch: func(n uint64) driver.Ledger { return store.AtDriverEpoch(n) }, Once: once, Hub: store.Reach, HostDriver: host.Driver, Actor: store.Principal}
	appliesPending(d, control)
	d.Train = &driver.Train{Ledger: store, Actor: store.Principal, Control: control, Log: os.Stdout, Tick: tick,
		Bin: bin}
	if !once {
		selfReload(ctx, d, control, exe, host, claim)
	}
	d.Train.Running = running(d, exe)
	if !once {
		stopDrains, err := drainOnSignal(ctx, dir, d)
		if err != nil {
			return err
		}
		defer stopDrains()
	}
	var t sweeper = d
	if !once {
		s := d.Begin(ctx)
		defer s.End()
		t = joinedSweeps{Driver: d, sweeps: s}
	}
	serviceReady(os.Stdout)
	err = followHub(ctx, store, t, control, once, os.Stdout)
	if once {
		d.Wait()
		d.ReleaseLease()
		return err
	}
	if ctx.Err() != nil {
		fmt.Println("satelle serve: stopping: no new work; live sessions keep running, handed over to the next satelle serve")
	}
	d.Stop(stopGrace)
	d.ReleaseLease()
	return err
}

func appliesPending(d *driver.Driver, control string) {
	var harnessCommitted bool
	d.ApplySource = func(rev string) factory.PolicySource {
		harnessCommitted = false
		return appliedSource(control, rev, nil, &harnessCommitted)
	}
	d.Applied = func(rep factory.ApplyReport) {
		harnessApplied(control, rep.Revision, harnessCommitted, os.Stdout)
	}
}

func hostLimitRefused(dir, control string, host policy.HostDriver) error {
	if host.MaxParallel == nil {
		return nil
	}
	s, err := replica.Snapshot(dir)
	if err != nil || s.Policy == nil || s.Policy.Revision == "" {
		return nil
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return nil
	}
	if _, err := host.Sessions(pol.Driver.MaxParallel); err != nil {
		return refused(fmt.Errorf("%w; satelle serve does not start on this host until it is lowered or removed", err))
	}
	return nil
}

func leaseMinter(settings policy.HubSettings, principal string) (driver.LeaseMinter, error) {
	cred, err := hub.SignedIn(settings.Hub, principal)
	switch {
	case errors.Is(err, hub.ErrNotSignedIn) && settings.Auth != policy.AuthLogin:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("satelle serve drives with the driver principal's device grant: %w (satelle login %s --device --as %s)", err, hub.HubURL(settings.Hub), principal)
	case cred.Kind != hub.KindDevice:
		return nil, refused(fmt.Errorf("satelle serve drives with the driver principal's device grant, but hubs.toml holds a %s sign-in for %s; its sessions would act with it. Run satelle login %s --device --as %s", cred.Kind, principal, hub.HubURL(settings.Hub), principal))
	}
	return hub.LeaseExchange{Hub: settings.Hub, CA: settings.CA, Driver: principal}, nil
}

func serviceReady(log io.Writer) {
	if err := driver.SdNotify("READY=1"); err != nil {
		fmt.Fprintf(log, "satelle serve: READY=1 to the service manager: %v\n", err)
	}
}

func watchdogTicker(getenv func(string) string) (<-chan time.Time, func()) {
	usec, err := strconv.ParseInt(getenv("WATCHDOG_USEC"), 10, 64)
	if err != nil || usec <= 0 || getenv("NOTIFY_SOCKET") == "" {
		return nil, func() {}
	}
	t := time.NewTicker(time.Duration(usec) * time.Microsecond / 2)
	return t.C, t.Stop
}

func watchdogPing(log io.Writer) {
	if err := driver.SdNotify("WATCHDOG=1"); err != nil {
		fmt.Fprintf(log, "watchdog: %v\n", err)
	}
}

type joinedSweeps struct {
	*driver.Driver
	sweeps *driver.Sweeps
}

func (j joinedSweeps) Sweep(context.Context) error {
	err := j.sweeps.Sweep()
	if !errors.Is(err, driver.ErrRevoked) {
		j.sweeps.After(err)
	}
	return err
}

func (j joinedSweeps) Between() bool { return j.sweeps.Between() }

type reexecutes interface {
	Between() bool
}

type sweeper interface {
	Sweep(context.Context) error
	Next() time.Time
}

type drainer interface {
	Drained() bool
	Woken() <-chan struct{}
}

func followHub(ctx context.Context, store *replica.Store, t sweeper, control string, once bool, log io.Writer) error {
	if err := store.Sync(ctx, false); err != nil && ctx.Err() == nil {
		age, _ := store.Age()
		fmt.Fprintf(log, "satelle serve: %s\n", unreachable(age, err))
	}
	if err := remoteRefusedNow(store, control); err != nil {
		return err
	}
	if once {
		return t.Sweep(ctx)
	}
	fmt.Fprintf(log, "satelle serve: joined as %s; driving %s as it follows the hub's head: one long poll on the hub, a sweep when it returns new events or a deadline falls due, no timed pull; items are claimed at the hub\n", store.Principal, control)
	moved := make(chan struct{}, 1)
	follow, stop := context.WithCancel(ctx)
	defer stop()
	down := false
	go store.Follow(follow, func(f replica.Followed) {
		revoked := hub.Revoked(f.Err)
		switch {
		case revoked:
			fmt.Fprintf(log, "satelle serve: the hub refused the long poll with 403 (%v); the next sweep stops serve\n", f.Err)
		case f.Err != nil && !down:
			fmt.Fprintf(log, "satelle serve: %s; retrying in %s, doubling to %s\n", unreachable(f.Age, f.Err), f.Retry, replica.RetryLast)
		case f.Err == nil && down:
			fmt.Fprintln(log, "satelle serve: the hub answers the long poll again")
		}
		down = f.Err != nil
		if f.Moved || revoked {
			select {
			case moved <- struct{}{}:
			default:
			}
		}
	})
	alive, stopAlive := watchdogTicker(os.Getenv)
	defer stopAlive()
	var woken <-chan struct{}
	dr, drains := t.(drainer)
	if drains {
		woken = dr.Woken()
	}
	for {
		if err := remoteRefusedNow(store, control); err != nil {
			return err
		}
		err := t.Sweep(ctx)
		if errors.Is(err, driver.ErrRevoked) {
			return err
		}
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(log, "sweep: %v\n", err)
		}
		if drains && dr.Drained() {
			fmt.Fprintln(log, "satelle serve: drained: no session, check, review or train pass is left running")
			return nil
		}
		if r, ok := t.(reexecutes); ok && r.Between() {
			return nil
		}
		if alive != nil {
			watchdogPing(log)
		}
		timer := deadline(t.Next())
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-moved:
				waiting = false
			case <-woken:
				waiting = false
			case <-timer.C:
				waiting = false
			case <-alive:
				watchdogPing(log)
			}
		}
		timer.Stop()
	}
}

func deadline(next time.Time) *time.Timer {
	if next.IsZero() {
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		return timer
	}
	return time.NewTimer(time.Until(next))
}

func unreachable(age time.Duration, err error) string {
	return fmt.Sprintf("hub unreachable (replica %s old; commands are refused until it answers): %v", age.Round(time.Second), err)
}

// digestNow is the digest of the executable at path as it is now, fixed
// for the life of this process (the build it runs).
func digestNow(path string) func() string {
	digest, _ := driver.Digest(path)
	return func() string { return digest }
}
