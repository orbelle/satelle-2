package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
)

var pressureDir = "/proc/pressure"

type resource struct {
	name  string
	limit float64
}

func (p Pressure) limits() []resource {
	return []resource{{"cpu", p.CPU}, {"memory", p.Memory}, {"io", p.IO}}
}

func pressed(name string) (float64, error) {
	data, err := os.ReadFile(filepath.Join(pressureDir, name))
	if err != nil {
		return 0, err
	}
	for _, field := range strings.Fields(string(data)) {
		if v, ok := strings.CutPrefix(field, "avg10="); ok {
			return strconv.ParseFloat(v, 64)
		}
	}
	return 0, fmt.Errorf("%s of this machine holds no avg10", name)
}

func (p Pressure) measured() (all []cloud.Measure) {
	for _, r := range p.limits() {
		if now, err := pressed(r.name); err == nil {
			all = append(all, cloud.Measure{Name: r.name, Now: now, Limit: r.limit})
		}
	}
	return all
}

func (p Pressure) over() string {
	for _, r := range p.limits() {
		if r.limit == 0 {
			continue
		}
		now, err := pressed(r.name)
		if err != nil {
			return fmt.Sprintf("the pressure of this machine cannot be read, and %s has a limit: %v", r.name, err)
		}
		if now > r.limit {
			return fmt.Sprintf("this machine is under pressure: %s is at %.0f of the %.0f allowed", r.name, now, r.limit)
		}
	}
	return ""
}
