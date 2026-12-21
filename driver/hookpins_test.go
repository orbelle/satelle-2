package driver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func pinHooks(t *testing.T, checkout, bin string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(hook.PinFile(checkout)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook.PinFile(checkout), []byte(bin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repins(t *testing.T, f *factory.Factory) []factory.HooksRepinned {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.HooksRepinned
	for _, e := range s.Events {
		if e.Operation != factory.OpHooksRepinned {
			continue
		}
		var r factory.HooksRepinned
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestAC2DriverStartRepinsHooksOlderThanItsBinaryAndRecordsIt(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	bins := testutil.TempDir(t)
	bin, old, newer := filepath.Join(bins, "satelle"), filepath.Join(bins, "satelle-old"), filepath.Join(bins, "satelle-newer")
	fakeSatelle(t, bin, "2.2.237")
	fakeSatelle(t, old, "2.2.79-dev")
	fakeSatelle(t, newer, "2.2.240-dev")
	stale, ahead, unpinned, current, gone := testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t)
	pinHooks(t, stale, old)
	pinHooks(t, ahead, newer)
	pinHooks(t, current, bin)
	pinHooks(t, gone, filepath.Join(bins, "removed"))
	log := &syncLog{}
	d := &Driver{Factory: f, Control: testutil.TempDir(t), Log: log,
		Hooks: &HookPins{Checkouts: []string{stale, ahead, unpinned, current, gone}, Binary: bin, Version: "2.2.237"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.Begin(ctx).End()
	for c, want := range map[string]string{stale: bin, ahead: newer, current: bin, gone: bin} {
		if got := pinnedIn(c); got != want {
			t.Fatalf("AC2: %s pins %s, want %s\n%s", c, got, want, log.String())
		}
	}
	if _, err := os.Stat(hook.PinFile(unpinned)); err == nil {
		t.Fatal("AC2: a checkout with no pin was given one")
	}
	got := repins(t, f)
	if len(got) != 2 || got[0].Checkout != stale || got[0].Was != old || got[0].WasVersion != "2.2.79-dev" || got[0].Binary != bin || got[0].Version != "2.2.237" || got[0].Host == "" ||
		got[1].Checkout != gone || got[1].WasVersion != "" {
		t.Fatalf("AC2: hook.repinned %+v\n%s", got, log.String())
	}
	if !strings.Contains(log.String(), "re-pinned the hooks of "+stale) {
		t.Fatalf("AC2: the log does not name the re-pin:\n%s", log.String())
	}
	if c := d.leaseClaim(0); c.Hooks != "2.2.237" {
		t.Fatalf("AC2: the driver reports its hooks at %q, want 2.2.237", c.Hooks)
	}
	d.Begin(ctx).End()
	if n := len(repins(t, f)); n != 2 {
		t.Fatalf("AC2: a second start re-pinned again (%d records)", n)
	}
}

func TestAC2DriverUpdateRepinsHooksTheNewBuildOutdates(t *testing.T) {
	f, control := appliedControl(t, "")
	var d *Driver
	var bin string
	d, bin, execs, log := selfUpdatingDriver(t, f, control, func(context.Context) (string, string, error) {
		fakeSatelle(t, bin, "2.1.4")
		return "2.1.3", "2.1.4", nil
	})
	other := filepath.Join(testutil.TempDir(t), "satelle")
	fakeSatelle(t, other, "2.1.3")
	checkout := testutil.TempDir(t)
	pinHooks(t, checkout, other)
	d.Hooks = &HookPins{Checkouts: []string{checkout}, Binary: bin, Version: "2.1.3"}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := d.Serve(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	got := repins(t, f)
	if execs.Load() != 1 || pinnedIn(checkout) != bin || len(got) != 1 || got[0].WasVersion != "2.1.3" || got[0].Version != "2.1.4" {
		t.Fatalf("AC2: execs %d, pin %s, hook.repinned %+v\n%s", execs.Load(), pinnedIn(checkout), got, log.String())
	}
}
