package driver

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func driverUpdatedEvents(t *testing.T, f *factory.Factory) int {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range s.Events {
		if e.Operation == factory.OpDriverUpdated {
			n++
		}
	}
	return n
}

func selfUpdatingDriver(t *testing.T, f *factory.Factory, control string, update func(ctx context.Context) (string, string, error)) (*Driver, string, *atomic.Int32, *syncLog) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "satelle")
	fakeSatelle(t, bin, "2.1.3")
	r, err := NewReloader(bin, []string{bin, "serve"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Poll = 5 * time.Millisecond
	execs := &atomic.Int32{}
	r.Exec = func(string, []string, []string) error { execs.Add(1); return nil }
	log := &syncLog{}
	d := &Driver{Factory: f, Control: control, Log: log, Reload: r, SelfUpdate: &SelfUpdate{Every: time.Millisecond, Update: update}}
	return d, bin, execs, log
}

func TestAC6SelfUpdateWaitsForAnAppliedPolicy(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	var updates atomic.Int32
	d, _, execs, log := selfUpdatingDriver(t, f, testutil.TempDir(t), func(context.Context) (string, string, error) {
		updates.Add(1)
		return "2.1.3", "2.1.4", nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if updates.Load() != 0 || execs.Load() != 0 || driverUpdatedEvents(t, f) != 0 {
		t.Fatalf("AC6: with no applied policy serve updated %d times, re-executed %d times\n%s", updates.Load(), execs.Load(), log.String())
	}
}

func TestAC6SelfUpdateRestartsIntoABinaryAlreadyReplacedWithoutDownloadingAgain(t *testing.T) {
	f, control := appliedControl(t, "")
	var updates atomic.Int32
	d, bin, execs, log := selfUpdatingDriver(t, f, control, func(context.Context) (string, string, error) {
		updates.Add(1)
		return "2.1.3", "2.1.5", nil
	})
	fakeSatelle(t, bin, "2.1.4")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if updates.Load() != 0 || execs.Load() != 1 || driverUpdatedEvents(t, f) != 0 {
		t.Fatalf("AC6: updates %d, execs %d over a binary replaced by satelle update\n%s", updates.Load(), execs.Load(), log.String())
	}
}

func TestAC6SelfUpdateNeverReexecutesOnceADrainArrives(t *testing.T) {
	f, control := appliedControl(t, "")
	var d *Driver
	var bin string
	d, bin, execs, log := selfUpdatingDriver(t, f, control, func(context.Context) (string, string, error) {
		d.Drain()
		fakeSatelle(t, bin, "2.1.4")
		return "2.1.3", "2.1.4", nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatalf("AC6: serve did not stop once drained\n%s", log.String())
	}
	if execs.Load() != 0 || driverUpdatedEvents(t, f) != 1 || !strings.Contains(log.String(), "drained") {
		t.Fatalf("AC6: execs %d after a drain during the update\n%s", execs.Load(), log.String())
	}
}
