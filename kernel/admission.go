package kernel

import (
	"fmt"
	"regexp"
)

var pressureName = regexp.MustCompile(`^[a-z]+$`)

func ValidPressureLimit(name string, limit float64) string {
	switch {
	case !pressureName.MatchString(name):
		return fmt.Sprintf("pressure %q names no pressure file (cpu, io or memory)", name)
	case limit <= 0 || limit > 100:
		return fmt.Sprintf("pressure limit %s = %g is not a percentage above 0 and at most 100", name, limit)
	}
	return ""
}

func ValidBuffer(name string, buffer int) string {
	if buffer < 1 {
		return fmt.Sprintf("buffer %s = %d is not one or more", name, buffer)
	}
	return ""
}

func (p Process) UsesResource(st Station, name string) bool {
	for _, g := range st.Gates {
		if gate := p.Gates[g]; gate.Kind == "check" && gate.Builtin == "" && gate.Resource == name {
			return true
		}
	}
	return false
}

func (p Process) BufferNamed(name string) bool {
	for _, flow := range p.Workflows {
		for station, st := range flow.Stations {
			if station == name || p.UsesResource(st, name) {
				return true
			}
		}
	}
	return false
}

func (p Process) BufferRoute(flow Flow, name string) (limited, upstream map[string]bool) {
	limited, upstream = map[string]bool{}, map[string]bool{}
	for station, st := range flow.Stations {
		if station == name || p.UsesResource(st, name) {
			limited[station] = true
		}
	}
	if len(limited) == 0 {
		return limited, upstream
	}
	for station := range flow.Stations {
		if limited[station] {
			continue
		}
		seen := map[string]bool{}
		for at := flow.Stations[station].Next; at != "" && !seen[at]; at = flow.Stations[at].Next {
			seen[at] = true
			if limited[at] {
				upstream[station] = true
				break
			}
		}
	}
	return limited, upstream
}

func (p Process) diagnoseAdmission() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Driver.Pressure) {
		if why := ValidPressureLimit(name, p.Driver.Pressure[name]); why != "" {
			out = append(out, diagnostic(repoFile, "driver.pressure."+name, why,
				"the host would read no pressure for it, or hold every session or none", "set a percentage above 0 and at most 100 for cpu, io or memory"))
		}
	}
	for _, name := range names(p.Driver.Buffers) {
		loc := "driver.buffers." + name
		if why := ValidBuffer(name, p.Driver.Buffers[name]); why != "" {
			out = append(out, diagnostic(repoFile, loc, why, "every route through it would start no new session", "set a buffer of one or more"))
		}
		if !p.BufferNamed(name) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("buffer names %q, which is no station and no resource a command check declares", name),
				"the buffer would hold back no route", "name a station or a resource a command check declares with resource = \"NAME\""))
		}
	}
	return out
}
