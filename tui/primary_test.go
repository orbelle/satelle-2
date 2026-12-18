package tui

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func TestAC9TheMonitorShowsThePrimarysHostAndEpoch(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	s := &factory.State{DriverLease: &factory.DriverLease{Epoch: 4, Holder: "driver", Host: "machine-b", Version: "2.0.1", Commit: "abcdef1234",
		Until: now.Add(time.Minute).UnixMilli()}}
	f := fixture()
	f.Primary = frame.PrimaryOf(s, now)
	want := "primary: machine-b epoch 4 (driver, build 2.0.1 abcdef1, until 2026-12-18T09:01:00Z)"
	if lines := Render(f, View{}, 120, 0); !slices.Contains(lines, want) {
		t.Fatalf("AC9: no %q in\n%v", want, lines)
	}
	s.DriverLease.Released = true
	if p := frame.PrimaryOf(s, now); p.Live || p.Line() != "primary: none (the driver lease of epoch 4 on machine-b is released or lapsed; a standby claims it at its next sweep)" {
		t.Fatalf("AC9: a released lease reads %+v: %s", p, p.Line())
	}
}
