package driver

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2TheDriverReportsItsHostsCPUAndIOPressureWithItsLimit(t *testing.T) {
	host := admissionHost(t, "nuc", "pressure = { cpu = 30.0 }\n", map[string]string{"cpu": "34.60", "io": "2.50"})
	d, f := reportingDriver(t, false)
	d.Control = host.Control
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	a := d.admission(routePolicy(), s, f.Now().UnixMilli())
	d.report(s, 4, 2, true, a.report, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	r := s.Drivers["nuc"]
	if r == nil || r.Pressure == nil || *r.Pressure != (factory.Pressure{CPU: 34.6, IO: 2.5}) || r.MaxReviewers != 2 {
		t.Fatalf("AC2: the driver report is %+v", r)
	}
	hosts := s.Hosts(f.Now().UnixMilli())
	if len(hosts) != 1 || hosts[0].Pressure == nil || hosts[0].Pressure.IO != 2.5 {
		t.Fatalf("AC2: hosts %+v", hosts)
	}
	if p, over := hosts[0].OverLimit(); !over || p.Resource != "cpu" || p.Avg60 != 34.6 || p.Limit != 30 {
		t.Fatalf("AC3: nuc at cpu 34.6 over 30: %+v %v", p, over)
	}
}

func TestAC2AHostWithNoPressureLimitStillReportsItsPressure(t *testing.T) {
	host := admissionHost(t, "nuc", "", map[string]string{"cpu": "4.00", "io": "1.50"})
	d, f := reportingDriver(t, false)
	d.Control = host.Control
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.report(s, 4, 2, true, nil, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	r := s.Drivers["nuc"]
	if r == nil || r.Pressure == nil || *r.Pressure != (factory.Pressure{CPU: 4, IO: 1.5}) || r.Admission != nil {
		t.Fatalf("AC2: the driver report is %+v", r)
	}
	if _, over := s.Hosts(f.Now().UnixMilli())[0].OverLimit(); over {
		t.Fatal("AC3: a host with no limit is never over it")
	}
}

func TestAC2AHostWithoutPressureFilesReportsNone(t *testing.T) {
	if p := ReadPressure(t.TempDir()); p != nil {
		t.Fatalf("AC2: no /proc/pressure reads as %+v", p)
	}
}
