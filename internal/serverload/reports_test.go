package serverload

import (
	"strings"
	"testing"
	"time"
)

func TestAC4TheHarnessReadsTheServersCPUFromItsCgroup(t *testing.T) {
	got, err := cgroupCPU("usage_usec 2500\nuser_usec 2000\nsystem_usec 500\n")
	if err != nil || got != 2500*time.Microsecond {
		t.Fatalf("AC4: cpu.stat usage_usec 2500 read as %s, %v", got, err)
	}
	if _, err := cgroupCPU("user_usec 2000\n"); err == nil {
		t.Fatal("AC4: a cpu.stat without usage_usec was read")
	}
}

func TestAC4AnIntervalInterleavesItsReportsWithItsObservations(t *testing.T) {
	var got []string
	for _, e := range (ReportMix{Hosts: 1, Reports: 3, Observations: 8}).interval(0) {
		if e.Report != nil {
			got = append(got, "r")
		} else {
			got = append(got, "o")
		}
	}
	if strings.Join(got, "") != "roooroooroo" {
		t.Fatalf("AC4: an interval of 3 reports and 8 observations is %s", strings.Join(got, ""))
	}
}

func TestAC4BatchedStateReportsCostTheHubAFifthOfThoseSentOneByOne(t *testing.T) {
	r, logs, err := MeasureReports(t.Context(), t.TempDir(), "test", ReportLimits, ProductionMix)
	if err != nil {
		t.Fatalf("AC4: %v\n%s", err, logs)
	}
	t.Logf("AC4: %s", r.Notes())
	if r.CPUs != 1.0/16 {
		t.Errorf("AC4: satelle-server ran with %v CPUs, want a 1/16 quota", r.CPUs)
	}
	if want := ProductionMix.Hosts * ProductionMix.Intervals * ProductionMix.Turns; r.BatchedCommands != want || r.OneByOneCommands != want*ProductionMix.Entries() {
		t.Errorf("AC4: %d batched and %d single commands, want %d and %d", r.BatchedCommands, r.OneByOneCommands, want, want*ProductionMix.Entries())
	}
	if r.OneByOne <= 0 {
		t.Fatalf("AC4: the reports sent one by one measured %s of CPU", r.OneByOne)
	}
	if breach := r.Breach(); breach != "" {
		t.Fatalf("AC4: %s", breach)
	}
}
