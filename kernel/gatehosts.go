package kernel

import (
	"fmt"
	"slices"
	"strings"
)

func (p Process) StationGateHosts(st Station) ([]string, bool) {
	var hosts []string
	named := false
	for _, name := range st.Gates {
		g := p.Gates[name]
		if g.Kind != "check" || g.Builtin != "" {
			continue
		}
		list, ok := p.Driver.GateHosts[g.Resource]
		if !ok {
			continue
		}
		if !named {
			hosts, named = slices.Clone(list), true
			continue
		}
		hosts = slices.DeleteFunc(hosts, func(h string) bool { return !slices.Contains(list, h) })
	}
	return hosts, named
}

func (p Process) diagnoseGateHosts() Diagnostics {
	declared := map[string]bool{}
	for _, g := range p.Gates {
		if g.Kind == "check" && g.Builtin == "" && g.Resource != "" {
			declared[g.Resource] = true
		}
	}
	var out Diagnostics
	for _, resource := range names(p.Driver.GateHosts) {
		loc := "driver.gate_hosts." + resource
		if !declared[resource] {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("gate_hosts names resource %q, which no command check declares", resource),
				"no gate would run on the named hosts", "name a resource a command check declares with resource = \"NAME\""))
		}
		hosts := p.Driver.GateHosts[resource]
		if len(hosts) == 0 {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("gate_hosts names no host for resource %q", resource),
				"the resource's gates would run on no named host and always wait for the primary", "list the hosts that run the resource's gates, or remove the entry"))
		}
		for i, h := range hosts {
			if strings.TrimSpace(h) == "" || strings.TrimSpace(h) != h || strings.Contains(h, ":") {
				out = append(out, diagnostic(repoFile, fmt.Sprintf("%s[%d]", loc, i), fmt.Sprintf("invalid gate host %q", h),
					"no host reports that name, so the gate would never run there", "name a host as its satelle serve reports it (satelle status lists the hosts)"))
			}
		}
	}
	return out
}
