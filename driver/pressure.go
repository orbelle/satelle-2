package driver

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

const DefaultPressureDir = "/proc/pressure"

func SomeAvg60(path string) (float64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		for _, kv := range fields[1:] {
			if v, ok := strings.CutPrefix(kv, "avg60="); ok {
				x, err := strconv.ParseFloat(v, 64)
				return x, err == nil
			}
		}
	}
	return 0, false
}

func ReadPressure(dir string) *factory.Pressure {
	cpu, okCPU := SomeAvg60(filepath.Join(dir, "cpu"))
	io, okIO := SomeAvg60(filepath.Join(dir, "io"))
	if !okCPU && !okIO {
		return nil
	}
	return &factory.Pressure{CPU: cpu, IO: io}
}

func (d *Driver) pressureDir() string {
	if d.PressureDir != "" {
		return d.PressureDir
	}
	return DefaultPressureDir
}
