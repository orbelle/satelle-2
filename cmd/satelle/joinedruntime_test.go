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
