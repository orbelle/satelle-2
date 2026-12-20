package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC3UpdateFindsAJoinedServeFromTheRuntimeRecordItWroteAtStart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", testutil.TempDir(t))
	control := testutil.TempDir(t)
	bin := filepath.Join(testutil.TempDir(t), "satelle")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	joined := &driver.Driver{Control: control, Bin: bin, Build: driver.Build{Version: "2.2.146", Kind: "release"}, Hub: func() error { return nil }}
	joined.RecordRuntime()

	serves := servesFor(liveServes(control), resolvedPath(control))
	if len(serves) != 1 || serves[0].runtime.PID != os.Getpid() || serves[0].runtime.Version != "2.2.146" || !serves[0].runtime.NoReload {
		t.Fatalf("AC3: the joined serve is not found from its runtime record: %+v", serves)
	}
	var out bytes.Buffer
	reportServes(&out, serves, resolvedPath(bin), "2.2.150")
	want := fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (2.2.146, release build): it has no binary reload, so it runs 2.2.146 until it starts again: run satelle serve --drain in %s, then start satelle serve there once it has stopped\n",
		os.Getpid(), resolvedPath(control), bin, resolvedPath(control))
	if got := out.String(); got != want {
		t.Fatalf("AC3: update reports\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(out.String(), "reloads onto") {
		t.Fatalf("AC3: update says a serve with no binary reload reloads: %s", out.String())
	}
}

func TestAC1DoctorSaysAJoinedServeHasNoBinaryReloadInsteadOfClaimingRollbackGuarded(t *testing.T) {
	control := testutil.TempDir(t)
	bin := filepath.Join(testutil.TempDir(t), "satelle")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	joined := &driver.Driver{Control: control, Bin: bin, Build: driver.Build{Version: "2.2.146", Kind: "release"}, Hub: func() error { return nil }}
	joined.RecordRuntime()

	var out bytes.Buffer
	reportUpgrade(&out, control, &policy.Policy{})
	want := fmt.Sprintf("upgrade: satelle serve (pid %d) runs %s with no binary reload (self-reload was unavailable when it started, or it runs once), so [driver] reload does not move it and rollback does not apply: it runs its build until it starts again\n", os.Getpid(), bin)
	if got := out.String(); got != want {
		t.Fatalf("AC1: doctor reports\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(out.String(), "rollback guarded") {
		t.Fatalf("AC1: doctor claims rollback guarded for a joined serve: %s", out.String())
	}
}

func TestAC3UpdateNamesTheServiceRestartForAJoinedServeUnderAUnit(t *testing.T) {
	bin := filepath.Join(testutil.TempDir(t), "satelle")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	control := resolvedPath(testutil.TempDir(t))
	s := liveServe{
		control: control,
		runtime: driver.Runtime{PID: 4242, Path: bin, NoReload: true, Build: driver.Build{Version: "2.2.146", Kind: "release"}},
		unit:    &installedUnit{Path: "/units/satelle-serve-x.service", Bin: bin, Checkout: control},
	}
	want := fmt.Sprintf("satelle serve (pid 4242) for %s runs %s (2.2.146, release build): it has no binary reload, so it runs 2.2.146 until it starts again: run satelle service restart in %s", control, bin, control)
	if got := serveMove(s, resolvedPath(bin), "2.2.150"); got != want {
		t.Fatalf("AC3: update reports\n%s\nwant\n%s", got, want)
	}
}
