package factory

import (
	"testing"
	"time"
)

func TestAC1EachJoinedWorkerReportsItsAgentsAndOnlyLiveWorkersCount(t *testing.T) {
	f, _ := trainLedger(t)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	limit := 2
	home := []ReportedAgent{{Agent: "claude", Availability: "available"}}
	nuc := []ReportedAgent{{Agent: "claude", Availability: "cooling", Until: "2026-12-20T10:00:00Z", Cause: "signed out"}}
	if err := f.ReportDriver("satelle", DriverClaim{Host: "home", MaxParallel: &limit, HostAgents: home}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(HostLive - time.Second)
	if err := f.ReportDriver("satelle", DriverClaim{Host: "nuc", MaxParallel: &limit, HostAgents: nuc}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got := s.WorkerAgents(now.UnixMilli())
	if len(got) != 2 || got[0].Host != "home" || !SameAgents(got[0].Agents, home) || got[1].Host != "nuc" || !SameAgents(got[1].Agents, nuc) {
		t.Fatalf("AC1: the workers' agents %+v", got)
	}
	if r := s.Drivers["nuc"]; r == nil || !SameAgents(r.Agents, nuc) {
		t.Fatalf("AC1: the hub does not keep nuc's agents in its driver report: %+v", r)
	}
	if reports := driverEvents(t, f, OpDriverReport); len(reports) != 0 {
		t.Fatalf("AC1: driver.report appended events %v", reports)
	}
	got = s.WorkerAgents(now.Add(2 * time.Second).UnixMilli())
	if len(got) != 1 || got[0].Host != "nuc" {
		t.Fatalf("AC1: home's report has lapsed, yet the reporting workers are %+v", got)
	}
}

func TestAC1AWorkerReportsAgainWhenItsAgentsChange(t *testing.T) {
	f, _ := trainLedger(t)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	limit := 2
	c := DriverClaim{Host: "nuc", MaxParallel: &limit, HostAgents: []ReportedAgent{{Agent: "claude", Availability: "available"}}}
	if err := f.ReportDriver("satelle", c); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.ReportDue("nuc", c, now.UnixMilli()) {
		t.Fatal("AC1: an unchanged report falls due at once")
	}
	c.HostAgents = []ReportedAgent{{Agent: "claude", Availability: "cooling", Until: "2026-12-20T10:00:00Z", Cause: "signed out"}}
	if !s.ReportDue("nuc", c, now.UnixMilli()) {
		t.Fatal("AC1: a worker whose agent went unavailable waits for its next minute to say so")
	}
}
