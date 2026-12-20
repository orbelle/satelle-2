package ledgerpg

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// The hub's root cause (orchestrator RCA, 2026-12-20), story 1: the hub does
// no work for a client that has gone. These run on the real Postgres store.

func probed(t *testing.T, s *Store) factory.Head {
	t.Helper()
	h, err := s.ProbeHead()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// holdLock holds the factory's lock until release is closed.
func holdLock(t *testing.T, s *Store) (release func()) {
	t.Helper()
	held, done, stop := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Serialize(func() error { close(held); <-stop; return nil })
	}()
	<-held
	var once sync.Once
	release = func() { once.Do(func() { close(stop); <-done }) }
	t.Cleanup(release)
	return release
}

func waitErr(t *testing.T, errc <-chan error) error {
	t.Helper()
	select {
	case err := <-errc:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the command still waits ten seconds on")
		return nil
	}
}

// AC1: a command whose client's request ended before the command took the
// factory's lock is not run and nothing is committed: gone before it
// arrived, gone while it waited in line, and gone while it ran.
func TestAC1ACommandWhoseClientHasGoneIsNotRunAndCommitsNothing(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	before := probed(t, store)
	as := func(ctx context.Context) *factory.Factory { g := *f; g.Context = ctx; return &g }

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if err := as(gone).AddPrincipal("bob", "gone-before", kernelDeveloper); !errors.Is(err, context.Canceled) {
		t.Fatalf("AC1: a command whose client had gone ran: %v", err)
	}

	release := holdLock(t, store)
	waiting, cancelWaiting := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- as(waiting).AddPrincipal("bob", "gone-in-line", kernelDeveloper) }()
	// Give the command time to join the line behind the held lock; either
	// way (in line or not yet) its client's going must stop it.
	time.Sleep(100 * time.Millisecond)
	cancelWaiting()
	err := waitErr(t, errc)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, factory.ErrShed) {
		t.Fatalf("AC1: a command whose client went while it waited for the lock: %v", err)
	}
	release()

	running, cancelRunning := context.WithCancel(context.Background())
	g := as(running)
	g.Guard = func(*factory.State) error { cancelRunning(); return nil } // the client goes once the command holds the lock
	if err := g.AddPrincipal("bob", "gone-while-running", kernelDeveloper); !errors.Is(err, context.Canceled) {
		t.Fatalf("AC1: a command whose client went while it ran: %v", err)
	}

	if after := probed(t, store); after != before {
		t.Fatalf("AC1: commands for clients that had gone moved the head from %v to %v", before, after)
	}
	if waiting, _ := store.Line(); waiting != 0 {
		t.Fatalf("AC1: %d commands are still in the line", waiting)
	}
	live, cancelLive := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelLive()
	if err := as(live).AddPrincipal("bob", "waited-for", kernelDeveloper); err != nil {
		t.Fatalf("a command whose client waits: %v", err)
	}
	if after := probed(t, store); after.Seq != before.Seq+1 {
		t.Fatalf("the command whose client waited committed %d events", after.Seq-before.Seq)
	}
}

// AC2: when the line's expected wait is longer than the request's deadline,
// the command is refused at once with a Retry-After and is never queued.
func TestAC2ALineLongerThanTheDeadlineIsRefusedAtOnceWithRetryAfter(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	if err := store.Serialize(func() error { time.Sleep(300 * time.Millisecond); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, hold := store.Line(); hold < 250*time.Millisecond {
		t.Fatalf("the line learned a hold of %v from a 300ms transaction", hold)
	}
	before := probed(t, store)
	release := holdLock(t, store)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	g := *f
	g.Context = ctx
	err := g.AddPrincipal("bob", "shed", kernelDeveloper)
	var shed *factory.ShedError
	// Refused at once: a command that had waited in line would carry its
	// request's end (shed.Err) and would still be in the line.
	if !errors.As(err, &shed) || shed.Err != nil || shed.RetryAfter < time.Second {
		t.Fatalf("AC2: a command the line cannot serve within its deadline: %v", err)
	}
	if waiting, _ := store.Line(); waiting != 1 {
		t.Fatalf("AC2: the shed command was queued: %d in line", waiting)
	}
	release()
	if after := probed(t, store); after != before {
		t.Fatalf("AC2: the shed command committed: %v to %v", before, after)
	}
}

// AC4 (scaled to seconds): offered well over the rate the store sustains,
// with every client giving up at its deadline, no command is committed after
// its client had gone (a command is committed only while its client waits,
// and every command its client saw fail committed nothing), and once the
// load drops the hub answers within the deadline again.
func TestAC4UnderOverloadNoCommandCommitsForAGoneClientAndTheHubRecovers(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	const clients, deadline, work = 30, 400 * time.Millisecond, 60 * time.Millisecond
	type outcome struct {
		name string
		err  error
	}
	out := make([]outcome, clients)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Go(func() {
			name := fmt.Sprintf("client-%02d", i)
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			defer cancel()
			g := *f
			g.Context = ctx
			g.Guard = func(*factory.State) error { time.Sleep(work); return nil } // a commit that costs CPU
			err := g.AddPrincipal("bob", name, kernelDeveloper)
			out[i] = outcome{name, err}
		})
	}
	wg.Wait()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var committed, shed int
	for _, o := range out {
		_, in := s.Authority[o.name]
		switch {
		case o.err == nil && !in:
			t.Errorf("AC4: %s was answered as committed and is not in the ledger", o.name)
		case o.err != nil && in:
			t.Errorf("AC4: %s was committed after its client was told it failed (%v)", o.name, o.err)
		case o.err == nil:
			committed++
		case errors.Is(o.err, factory.ErrShed), errors.Is(o.err, context.DeadlineExceeded):
			shed++
		default:
			t.Errorf("AC4: %s failed for another reason: %v", o.name, o.err)
		}
	}
	if committed == 0 || shed == 0 {
		t.Fatalf("AC4: the load was not over capacity: %d committed, %d shed or dropped", committed, shed)
	}
	if waiting, _ := store.Line(); waiting != 0 {
		t.Fatalf("AC4: %d commands are still in the line after the load", waiting)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	g := *f
	g.Context = ctx
	if err := g.AddPrincipal("bob", "after-the-load", kernelDeveloper); err != nil {
		t.Fatalf("AC4: after the load the hub did not answer within its deadline: %v", err)
	}
}

// Story 2 AC1 and AC2: two idle hosts heartbeating for an hour (the
// driver's renewal and each host's driver report, every minute) append no
// event; the lease and both reports are current for every reader.
func TestIdleHostsHeartbeatForAnHourWithoutAppendingAnEvent(t *testing.T) {
	db, _ := newDB(t)
	store, f := initFactory(t, db)
	now := time.Now()
	f.Clock = func() time.Time { return now }
	driver := kernel.Principal{Roles: []string{factory.DriverRole}}
	for _, p := range []string{"home", "nuc"} {
		if err := f.AddPrincipal("bob", p, driver); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.ClaimDriver("home", factory.DriverClaim{Host: "home"}); err != nil {
		t.Fatal(err)
	}
	limit := 2
	report := func() {
		t.Helper()
		for _, host := range []string{"home", "nuc"} {
			// Clients that read the hub's rows (as the hub marks them from
			// their header).
			if err := f.ReportDriver(host, factory.DriverClaim{Host: host, MaxParallel: &limit, Ready: true, ReadsRows: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	report() // each host's first report is a change, appended
	before := probed(t, store)
	for range 60 {
		now = now.Add(time.Minute)
		if _, err := f.RenewDriver("home", factory.DriverClaim{Host: "home", Epoch: 1}); err != nil {
			t.Fatal(err)
		}
		report()
	}
	if after := probed(t, store); after != before {
		t.Fatalf("AC1: an idle hour of heartbeats appended %d events", after.Seq-before.Seq)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.DriverLease.Until != now.UnixMilli()+factory.LeaseSeconds*1000 {
		t.Fatalf("AC2: the driver lease reads expiry %d after its last renewal at %d", s.DriverLease.Until, now.UnixMilli())
	}
	for _, host := range []string{"home", "nuc"} {
		if r := s.Drivers[host]; r == nil || r.At != now.UnixMilli() || r.MaxParallel != limit {
			t.Fatalf("AC2: host %s's report reads %+v", host, r)
		}
	}
	if hosts := s.Hosts(now.UnixMilli()); len(hosts) != 2 {
		t.Fatalf("AC2: the live hosts are %+v", hosts)
	}
}
