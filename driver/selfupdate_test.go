package driver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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

func updateFailures(t *testing.T, f *factory.Factory) []factory.DriverUpdateFailed {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.DriverUpdateFailed
	for _, e := range s.Events {
		if e.Operation != factory.OpDriverUpdateFailed {
			continue
		}
		var u factory.DriverUpdateFailed
		if err := json.Unmarshal([]byte(e.Evidence), &u); err != nil {
			t.Fatal(err)
		}
		out = append(out, u)
	}
	return out
}

func TestAC1SelfUpdateInstallsANewerReleaseRecordsItAndReloadsBetweenSweeps(t *testing.T) {
	f, control := appliedControl(t, "")
	var d *Driver
	var bin string
	var updates atomic.Int32
	d, bin, execs, log := selfUpdatingDriver(t, f, control, func(context.Context) (string, string, error) {
		updates.Add(1)
		fakeSatelle(t, bin, "2.1.4")
		return "2.1.3", "2.1.4", nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil || updates.Load() != 1 || execs.Load() != 1 || driverUpdatedEvents(t, f) != 1 || len(updateFailures(t, f)) != 0 {
		t.Fatalf("AC1: updates %d, execs %d, driver.updated %d\n%s", updates.Load(), execs.Load(), driverUpdatedEvents(t, f), log.String())
	}
	if !strings.Contains(log.String(), "installed release 2.1.4 over 2.1.3") {
		t.Fatalf("AC1: the log does not name the update:\n%s", log.String())
	}
}

func TestAC4AFailedSelfTestKeepsTheBuildAndIsRecordedOnce(t *testing.T) {
	f, control := appliedControl(t, "")
	var updates atomic.Int32
	d, bin, execs, log := selfUpdatingDriver(t, f, control, func(context.Context) (string, string, error) {
		updates.Add(1)
		return "2.1.3", "2.1.4", errors.New("updating to 2.1.4: self-test failed: the new binary reports \"\", not release 2.1.4; nothing changed")
	})
	before, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	got := updateFailures(t, f)
	if updates.Load() < 2 || execs.Load() != 0 || driverUpdatedEvents(t, f) != 0 || string(after) != string(before) {
		t.Fatalf("AC4: updates %d, execs %d, driver.updated %d, binary changed %v\n%s", updates.Load(), execs.Load(), driverUpdatedEvents(t, f), string(after) != string(before), log.String())
	}
	if len(got) != 1 || got[0].From != "2.1.3" || got[0].Release != "2.1.4" || got[0].Path != bin || !strings.Contains(got[0].Error, "self-test failed") || got[0].Host == "" {
		t.Fatalf("AC4: driver.update-failed %+v\n%s", got, log.String())
	}
	if !strings.Contains(log.String(), "serve keeps running its current build") {
		t.Fatalf("AC4: the log does not say the build is kept:\n%s", log.String())
	}
}
