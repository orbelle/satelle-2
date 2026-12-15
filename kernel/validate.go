package kernel

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Validate rejects blocking contradictions in a workflow declaration.
func Validate(file string, flow Flow) error {
	errs := Diagnose(file, flow).Errors()
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// Diagnose reports both blocking contradictions and non-blocking advisories.
func Diagnose(file string, flow Flow) Diagnostics {
	var out Diagnostics
	if flow.Start == "" {
		out = append(out, diagnostic(file, "flow.start", "start station is empty", "no work can enter the workflow", "set flow.start to a declared station"))
	} else if _, ok := flow.Stations[flow.Start]; !ok {
		out = append(out, diagnostic(file, "flow.start", fmt.Sprintf("start station %q is not declared", flow.Start), "no work can enter the workflow", "declare the start station or choose an existing station"))
	}
	if len(flow.Stations) == 0 {
		out = append(out, diagnostic(file, "flow.stations", "no stations are declared", "the workflow cannot perform any work", "declare at least the start station"))
	}

	for _, name := range stationNames(flow.Stations) {
		out = append(out, diagnoseStation(file, name, flow.Stations[name], flow.Stations)...)
	}
	for i, required := range flow.Required {
		location := fmt.Sprintf("flow.required[%d]", i)
		if required == "" {
			out = append(out, diagnostic(file, location, "required station is empty", "the workflow contains an obligation that can never be satisfied", "name a declared station or remove the empty requirement"))
			continue
		}
		if _, ok := flow.Stations[required]; !ok {
			out = append(out, diagnostic(file, location, fmt.Sprintf("required station %q is not declared", required), "the workflow contains an obligation that can never be satisfied", "declare the required station or remove it from required"))
		}
	}

	reachable := reachableStations(flow)
	for i, required := range flow.Required {
		if required == "" {
			continue
		}
		if _, declared := flow.Stations[required]; declared && !reachable[required] {
			out = append(out, diagnostic(file, fmt.Sprintf("flow.required[%d]", i), fmt.Sprintf("required station %q is not reachable from start %q", required, flow.Start), "affected work can never satisfy this required station or hold", "add a normal or failure route into the required station, or remove it if it is not required"))
		}
	}
	for _, name := range stationNames(flow.Stations) {
		if name != flow.Start && !reachable[name] {
			out = append(out, warning(file, stationLocation(name), fmt.Sprintf("station %q is declared but unreachable from start %q", name, flow.Start), "this valid route is unused until another reachable station points to it", "remove the station or add an explicit route from reachable workflow"))
		}
	}
	return out
}

func diagnoseStation(file, name string, station Station, stations map[string]Station) Diagnostics {
	var out Diagnostics
	if name == "" {
		out = append(out, diagnostic(file, `flow.stations[""]`, "station name is empty", "routes cannot refer to this station unambiguously", "use a non-empty station name"))
	}
	out = append(out, diagnoseRoute(file, name, "next", station.Next, stations)...)
	out = append(out, diagnoseRoute(file, name, "return", station.Failure, stations)...)
	out = append(out, diagnoseChecks(file, fmt.Sprintf("%s.checks", stationLocation(name)), station.Checks)...)
	loc := stationLocation(name)
	if station.Terminal && (station.Next != "" || station.Failure != "") {
		out = append(out, diagnostic(file, loc+".terminal", "terminal station has an outgoing route", "work cannot both end and continue", "remove the routes or set terminal = false"))
	}
	if station.Rounds < 0 || len(station.Gates) > 0 && station.Failure != "" && station.Rounds == 0 {
		out = append(out, diagnostic(file, loc+".rounds", "a gated return needs positive rounds", "rejections can repeat without raising a fault", "set rounds to a positive rejection limit"))
	}
	if len(station.Gates) > 0 && station.Failure == "" {
		out = append(out, warning(file, loc+".return", "no-return-path: gated station has no return", "a rejection can only hold the item", "declare a return station and rounds, or accept a hold here"))
	}
	out = append(out, diagnoseMode(file, loc+".mode", station.Mode)...)
	return out
}

func diagnoseRoute(file, station, field, target string, stations map[string]Station) Diagnostics {
	if target == "" {
		return nil
	}
	if _, ok := stations[target]; ok {
		return nil
	}
	return Diagnostics{diagnostic(file, fmt.Sprintf("%s.%s", stationLocation(station), field), fmt.Sprintf("%s route points to undeclared station %q", field, target), "work taking this route would leave the declared workflow", "declare the target station or remove the route")}
}

func diagnoseChecks(file, base string, checks []Check) Diagnostics {
	var out Diagnostics
	for i, check := range checks {
		location := fmt.Sprintf("%s[%d]", base, i)
		if check.Field == "" {
			out = append(out, diagnostic(file, location+".field", "check field is empty", "the obligation cannot be evaluated against work fields", "set field to the name of the required input"))
		}
		switch check.Op {
		case "present", "equal":
		case "matches":
			if _, err := regexp.Compile(check.Value); err != nil {
				out = append(out, diagnostic(file, location+".value", fmt.Sprintf("matches check has invalid regular expression: %v", err), "the obligation cannot be evaluated", "replace value with a valid Go regular expression"))
			}
		case "in":
			if strings.Trim(check.Value, ", ") == "" {
				out = append(out, diagnostic(file, location+".value", "in check lists no values", "every value would be refused", "list the allowed values, comma-separated"))
			}
		default:
			out = append(out, diagnostic(file, location+".op", fmt.Sprintf("unknown check operator %q", check.Op), "the obligation cannot be evaluated", "use one of: present, equal, matches, in"))
		}
	}
	return out
}

func reachableStations(flow Flow) map[string]bool {
	reachable := map[string]bool{}
	if flow.Start == "" {
		return reachable
	}
	if _, ok := flow.Stations[flow.Start]; !ok {
		return reachable
	}
	queue := []string{flow.Start}
	reachable[flow.Start] = true
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		station := flow.Stations[name]
		for _, target := range []string{station.Next, station.Failure} {
			if target == "" || reachable[target] {
				continue
			}
			if _, ok := flow.Stations[target]; !ok {
				continue
			}
			reachable[target] = true
			queue = append(queue, target)
		}
	}
	return reachable
}

func stationNames(stations map[string]Station) []string {
	names := make([]string, 0, len(stations))
	for name := range stations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func stationLocation(name string) string {
	return fmt.Sprintf("flow.stations[%q]", name)
}
