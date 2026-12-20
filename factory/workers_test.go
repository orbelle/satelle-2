package factory

import "testing"

func TestAC1AJoinedHostsReportCarriesItsVersion(t *testing.T) {
	f, _ := trainLedger(t)
	limit := 2
	if err := f.ReportDriver("m2", DriverClaim{Host: "machine-b", Version: "2.2.149", MaxParallel: &limit}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if r := s.Drivers["machine-b"]; r == nil || r.Version != "2.2.149" {
		t.Fatalf("AC1: the report holds %+v", r)
	}
	reports := driverEvents(t, f, OpDriverReport)
	if len(reports) != 1 || reports[0]["version"] != "2.2.149" {
		t.Fatalf("AC1: driver.report events %v", reports)
	}
	if !s.ReportDue("machine-b", DriverClaim{Host: "machine-b", Version: "2.2.150", MaxParallel: &limit}, s.Drivers["machine-b"].At) {
		t.Fatal("AC1: an upgraded host's version is not reported at once")
	}
}
