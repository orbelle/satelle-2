package driver

import (
	"cmp"

	"github.com/orbelle/satelle/v2/factory"
)

func ReadPressure(dir string) *factory.Pressure {
	cpu, errCPU := readPressure(dir, "cpu")
	io, errIO := readPressure(dir, "io")
	if errCPU != nil && errIO != nil {
		return nil
	}
	return &factory.Pressure{CPU: cpu, IO: io}
}

func (d *Driver) pressureDir() string {
	return cmp.Or(d.hostDriver().PressureDir, DefaultPressureDir)
}
