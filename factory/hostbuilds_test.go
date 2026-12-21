package factory

import (
	"testing"
	"time"
)

func TestAC3EachLiveHostReportsItsDriverAndHookBuilds(t *testing.T) {
	f, _ := trainLedger(t)
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	limit := 1
	home := DriverClaim{Host: "home", Version: "2.2.232", Hooks: "2.2.79-dev", MaxParallel: &limit}
	if err := f.ReportDriver("satelle", home); err != nil {
		t.Fatal(err)
	}
	if err := f.ReportDriver("satelle", DriverClaim{Host: "nuc", Version: "2.2.237", Hooks: "2.2.237", MaxParallel: &limit}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got := s.HostBuilds(now.UnixMilli())
	if len(got) != 2 || got[0] != (HostBuild{Host: "home", Version: "2.2.232", Hooks: "2.2.79-dev"}) || got[1] != (HostBuild{Host: "nuc", Version: "2.2.237", Hooks: "2.2.237"}) {
		t.Fatalf("AC3: host builds %+v", got)
	}
	if reports := driverEvents(t, f, OpDriverReport); len(reports) != 2 || reports[0]["hooks"] != "2.2.79-dev" {
		t.Fatalf("AC3: driver.report does not record the hook build: %v", reports)
	}
	home.Hooks = "2.2.237"
	if !s.ReportDue("home", home, now.UnixMilli()) {
		t.Fatal("AC3: a changed hook build is not reported until the next heartbeat")
	}
	if got := s.HostBuilds(now.Add(HostLive).UnixMilli()); len(got) != 0 {
		t.Fatalf("AC3: lapsed hosts are still named: %+v", got)
	}
}
