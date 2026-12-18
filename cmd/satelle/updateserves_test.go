package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func recordServe(t *testing.T, control string, r driver.Runtime) {
	t.Helper()
	data, _ := json.Marshal(r)
	if err := os.MkdirAll(filepath.Dir(driver.RuntimeFile(control)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driver.RuntimeFile(control), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func servesFor(serves []liveServe, controls ...string) []liveServe {
	var out []liveServe
	for _, s := range serves {
		for _, c := range controls {
			if s.control == c {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestAC2AC3UpdateNamesEachRunningServeAndTheStepThatMovesIt(t *testing.T) {
	config := testutil.TempDir(t)
	t.Setenv("XDG_CONFIG_HOME", config)
	host, _ := os.Hostname()
	bins := testutil.TempDir(t)
	target := filepath.Join(bins, "installed", "satelle")
	devBin := filepath.Join(bins, "checkout", "bin", "satelle")
	for _, p := range []string{target, devBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(bins, "satelle")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	same, byHand, unitOld, unitSame, stopped := testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t), testutil.TempDir(t)
	alive := func(path, version, kind string) driver.Runtime {
		return driver.Runtime{PID: os.Getpid(), Host: host, Path: path, Build: driver.Build{Version: version, Commit: "f3f82165b1e2", Kind: kind}}
	}
	recordServe(t, same, alive(link, "2.2.79", "release"))
	recordServe(t, byHand, alive(devBin, "2.2.79", "dev"))
	recordServe(t, unitOld, alive(devBin, "2.2.79", "dev"))
	recordServe(t, unitSame, alive(devBin, "2.2.79", "dev"))
	recordServe(t, stopped, driver.Runtime{PID: 1 << 30, Host: host, Path: devBin, Build: driver.Build{Version: "2.2.79", Kind: "dev"}})
	units := filepath.Join(config, "systemd", "user")
	if err := os.MkdirAll(units, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]serviceSpec{
		"old":     {Name: "old", Checkout: unitOld, Bin: devBin, EnvFile: filepath.Join(config, "old.env")},
		"same":    {Name: "same", Checkout: unitSame, Bin: link, EnvFile: filepath.Join(config, "same.env")},
		"stopped": {Name: "stopped", Checkout: stopped, Bin: devBin, EnvFile: filepath.Join(config, "stopped.env")},
	} {
		if err := os.WriteFile(filepath.Join(units, serviceUnitPrefix+name+serviceUnitSuffix), []byte(renderUnit(s)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	serves := servesFor(liveServes(byHand), same, byHand, unitOld, unitSame, stopped)
	if len(serves) != 3 {
		t.Fatalf("AC2: found %d of the serves named by a unit or this directory, want 3 (the stopped one and the one no unit or directory names are not found): %+v", len(serves), serves)
	}
	serves = append(serves, liveServe{control: same, runtime: alive(link, "2.2.79", "release")})
	var out bytes.Buffer
	reportServes(&out, serves, target, "2.2.90")
	got := out.String()
	for _, want := range []string{
		fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (2.2.79, dev build), not %s, so this update does not move it: run satelle serve --drain in %s, then start %s serve there once it has stopped\n", os.Getpid(), byHand, devBin, target, byHand, target),
		fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (2.2.79, dev build), not %s, so this update does not move it: run %s service install in %s (it points satelle-serve-old.service at %s and restarts it)\n", os.Getpid(), unitOld, devBin, target, target, unitOld, target),
		fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (2.2.79, dev build), not %s, so this update does not move it: run satelle service restart in %s (satelle-serve-same.service starts %s)\n", os.Getpid(), unitSame, devBin, target, unitSame, target),
		fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (2.2.79, release build): it reloads onto 2.2.90 between sweeps through its binary reload", os.Getpid(), same, link),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("AC2/AC3: the report lacks\n%s\nin\n%s", want, got)
		}
	}
	if strings.Contains(got, stopped) {
		t.Errorf("AC2: a serve no longer running is reported:\n%s", got)
	}

	out.Reset()
	reportServes(&out, []liveServe{{control: same, runtime: alive(link, "2.2.90", "release")}}, target, "2.2.90")
	if want := "): it runs 2.2.90 already\n"; !strings.HasSuffix(out.String(), want) {
		t.Errorf("AC3: a serve already on the release: %q", out.String())
	}
}
