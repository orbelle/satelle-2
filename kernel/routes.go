package kernel

import "fmt"

// RouteKind names the declared edge used by a workflow transition.
type RouteKind string

const (
	RouteNormal  RouteKind = "normal"
	RouteFailure RouteKind = "failure"
)

// NextStation returns the configured target for a normal or failure route.
func NextStation(file string, flow Flow, from string, kind RouteKind) (string, error) {
	field, err := routeField(file, kind)
	if err != nil {
		return "", err
	}
	if from == "" {
		return "", diagnostic(file, "route.from", "source station is empty", "the route cannot be checked against the workflow", "supply the current station")
	}
	station, ok := flow.Stations[from]
	if !ok {
		return "", diagnostic(file, "route.from", fmt.Sprintf("source station %q is not declared", from), "work cannot leave a station outside the workflow", "supply a declared station")
	}
	target := station.Next
	if kind == RouteFailure {
		target = station.Failure
	}
	if target == "" {
		return "", diagnostic(file, fmt.Sprintf("%s.%s", stationLocation(from), field), fmt.Sprintf("station %q has no %s route", from, kind), "work cannot advance on this route", "declare the route or choose a route that exists")
	}
	if _, ok := flow.Stations[target]; !ok {
		return "", diagnostic(file, fmt.Sprintf("%s.%s", stationLocation(from), field), fmt.Sprintf("%s route points to undeclared station %q", field, target), "work taking this route would leave the declared workflow", "declare the target station or remove the route")
	}
	return target, nil
}

// GuardRoute refuses an attempted transition that is not declared by the flow.
func GuardRoute(file string, flow Flow, from, to string, kind RouteKind) error {
	target, err := NextStation(file, flow, from, kind)
	if err != nil {
		return err
	}
	if to == "" {
		return diagnostic(file, "route.to", "target station is empty", "the route cannot be checked against the workflow", "supply the expected target station")
	}
	if target != to {
		field, _ := routeField(file, kind)
		return diagnostic(file, fmt.Sprintf("%s.%s", stationLocation(from), field), fmt.Sprintf("illegal %s route from %q to %q; declared target is %q", kind, from, to, target), "work cannot skip or redirect declared workflow routes", "advance to the declared target or change the workflow explicitly")
	}
	return nil
}

func routeField(file string, kind RouteKind) (string, error) {
	switch kind {
	case RouteNormal:
		return "next", nil
	case RouteFailure:
		return "failure", nil
	default:
		return "", diagnostic(file, "route.kind", fmt.Sprintf("unknown route kind %q", kind), "the route cannot be checked against the workflow", "use kernel.RouteNormal or kernel.RouteFailure")
	}
}
