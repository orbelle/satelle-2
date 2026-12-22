package host

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestTheLoadOfAMachineIsMeasuredAC2(t *testing.T) {
	was := pressureDir
	t.Cleanup(func() { pressureDir = was })
	pressureDir = t.TempDir()
	write(t, filepath.Join(pressureDir, "cpu"), "some avg10=12.50 avg60=1.00 avg300=0.00 total=1\n")
	write(t, filepath.Join(pressureDir, "io"), "some avg10=3.00 avg60=1.00 avg300=0.00 total=1\n")
	want := []cloud.Measure{{Name: "cpu", Now: 12.5, Limit: 40}, {Name: "io", Now: 3}}
	if got := (Pressure{CPU: 40, Memory: 10}).measured(); !slices.Equal(got, want) {
		t.Errorf("AC2: the load is %+v, and not %+v", got, want)
	}
}
