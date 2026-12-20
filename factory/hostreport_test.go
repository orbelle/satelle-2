package factory

import "testing"

// Review of d590ab1f, finding 1: a driver report is kept in place only when
// the client reads the hub's rows and nothing but its time changed; an
// older client's report, and any changed report, is appended, so a host on
// a release that reads state.Drivers from the chain alone still sees every
// host live.
func TestAHostReportIsKeptInPlaceOnlyWhenUnchangedFromAClientThatReadsRows(t *testing.T) {
	f, now := trainLedger(t)
	limit := 2
	report := func(c DriverClaim) int {
		t.Helper()
		before := len(driverEvents(t, f, OpDriverReport))
		if err := f.ReportDriver("m2", c); err != nil {
			t.Fatal(err)
		}
		return len(driverEvents(t, f, OpDriverReport)) - before
	}
	// chained is what a host that reads the chain alone holds: the sealed
	// state, without the rows.
	chained := func() *DriverReport {
		t.Helper()
		_, s, err := f.ledger().LoadHead()
		if err != nil {
			t.Fatal(err)
		}
		return s.Drivers["machine-b"]
	}
	newer := DriverClaim{Host: "machine-b", Version: "2.2.199", MaxParallel: &limit, ReadsRows: true}
	if n := report(newer); n != 1 {
		t.Fatalf("a host's first report appended %d events", n)
	}
	*now = now.Add(HostReportEvery)
	if n := report(newer); n != 0 {
		t.Fatalf("an unchanged report from a client that reads rows appended %d events", n)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if r := s.Drivers["machine-b"]; r == nil || r.At != now.UnixMilli() {
		t.Fatalf("the report kept in place reads %+v", r)
	}
	more := 3
	changed := newer
	changed.MaxParallel = &more
	*now = now.Add(HostReportEvery)
	if n := report(changed); n != 1 {
		t.Fatalf("a report that changes the host's capacity appended %d events", n)
	}
	if r := chained(); r == nil || r.MaxParallel != 3 || r.At != now.UnixMilli() {
		t.Fatalf("the chain does not carry the changed report: %+v", r)
	}

	older := DriverClaim{Host: "machine-b", Version: "2.2.198", MaxParallel: &more}
	for range 3 {
		*now = now.Add(HostReportEvery)
		if n := report(older); n != 1 {
			t.Fatalf("an unchanged report from an older client appended %d events", n)
		}
		r := chained()
		if r == nil || r.At != now.UnixMilli() || !r.live(now.UnixMilli()) {
			t.Fatalf("a host that reads the chain alone does not see the older client live: %+v", r)
		}
	}
}
