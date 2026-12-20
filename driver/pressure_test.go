package driver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2TheDriverReportsItsHostsCPUAndIOPressureWithItsLimit(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"cpu": "some avg10=40.00 avg60=34.60 avg300=20.00 total=123\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n",
		"io":  "some avg10=1.00 avg60=2.50 avg300=3.00 total=9\nfull avg10=1.00 avg60=9.00 avg300=1.00 total=9\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, f := reportingDriver(t, false)
	d.PressureDir = dir
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.report(s, 4, 2, 30, true, f.Now().UnixMilli())
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	r := s.Drivers["nuc"]
	if r == nil || r.Pressure == nil || *r.Pressure != (factory.Pressure{CPU: 34.6, IO: 2.5}) || r.PressureLimit != 30 {
		t.Fatalf("AC2: the driver report is %+v", r)
	}
	hosts := s.Hosts(f.Now().UnixMilli())
	if len(hosts) != 1 || hosts[0].Pressure == nil || hosts[0].Pressure.CPU != 34.6 {
		t.Fatalf("AC2: hosts %+v", hosts)
	}
	if res, p, over := hosts[0].OverLimit(); !over || res != factory.ResourceCPU || p != 34.6 {
		t.Fatalf("AC3: nuc at cpu 34.6 over 30: %v %v %v", res, p, over)
	}
}

func TestAC2AHostWithoutPressureFilesReportsNone(t *testing.T) {
	if p := ReadPressure(t.TempDir()); p != nil {
		t.Fatalf("AC2: no /proc/pressure reads as %+v", p)
	}
}
