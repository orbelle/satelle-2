package driver

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type silentRenewals struct {
	Ledger
	down *atomic.Bool
}

func (l silentRenewals) Renew(actor, id string, epoch uint64) (*factory.Item, error) {
	if l.down.Load() {
		return nil, fmt.Errorf("%w: renew: context deadline exceeded", hub.ErrUnreachable)
	}
	return l.Ledger.Renew(actor, id, epoch)
}

func TestAC1AHostKeepsTheItemItHoldsPastItsCachedLeaseExpiryWhileTheHubIsUnreachableAndReportsItHeld(t *testing.T) {
	f, clock, id, epoch := claimedForLaunch(t)
	down := &atomic.Bool{}
	down.Store(true)
	log := &syncLog{}
	d := &Driver{Control: t.TempDir(), Factory: silentRenewals{Ledger: f, down: down}, Log: log, Clock: clock.now, Tick: 5 * time.Millisecond, Host: "nuc",
		Hub: func() error { return nil }}
	if err := os.MkdirAll(d.runtime(), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k := d.keep(ctx, "driver-a", id, epoch)
	waitFor(t, "the held report", func() bool { return strings.Contains(log.String(), id+": held, hub unreachable since ") })
	clock.pass(factory.LeaseSeconds*time.Second + time.Minute)
	waitFor(t, "the cached expiry to pass", func() bool { return strings.Contains(log.String(), "passed its cached expiry") })
	time.Sleep(50 * time.Millisecond)
	select {
	case <-k.expired:
		t.Fatal("AC1: the session's keeper gave up at the cached lease expiry")
	case <-k.gone:
		t.Fatal("AC1: the lease was given up while the hub did not answer")
	default:
	}
	since, down2 := UnreachableSince(d.runtime())
	if !down2 || !slices.Equal(HeldThroughOutage(d.runtime()), []string{id}) {
		t.Fatalf("AC1: the host reports held %v, hub unreachable %v since %s", HeldThroughOutage(d.runtime()), down2, since)
	}
	if !strings.Contains(log.String(), "held, hub unreachable since "+since.UTC().Format(time.RFC3339)) || !strings.Contains(log.String(), "acts are kept on this host") {
		t.Fatalf("AC1: the log does not report %s held, hub unreachable since %s:\n%s", id, since, log.String())
	}
	if strings.Contains(log.String(), "reached its cached expiry") || strings.Contains(log.String(), "stopped session") {
		t.Fatalf("AC1: a session was stopped:\n%s", log.String())
	}
	k.stop()
	d.wg.Wait()
	if held := HeldThroughOutage(d.runtime()); len(held) != 0 {
		t.Fatalf("AC1: the host still reports %v held after its keeper stopped", held)
	}
}

func TestAC5AnOutageSaysAFreeSlotWaitsForTheHubAndTheItemsItHoldsContinue(t *testing.T) {
	f, clock, _, _ := claimedForLaunch(t)
	log := &syncLog{}
	d := &Driver{Control: t.TempDir(), Factory: f, Log: log, Clock: clock.now, Host: "nuc", Hub: func() error { return unreachable(context.Background()) }}
	if err := os.MkdirAll(d.runtime(), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.reachable(context.Background()); ok || err != nil {
		t.Fatalf("AC5: an unreachable hub was reachable %v (%v)", ok, err)
	}
	for _, want := range []string{"claims nothing and starts no new item", "a free slot waits for the hub", "the items it holds continue"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("AC5: the outage does not say %q:\n%s", want, log.String())
		}
	}
}
