package frame

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

type FlowTally struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	Waiting int `json:"waiting"`
	Held    int `json:"held"`
	Parked  int `json:"parked"`
	Queued  int `json:"queued"`
}

type FlowStation struct {
	Station string `json:"station"`
	FlowTally
}

type FlowCategory struct {
	Category string        `json:"category"`
	Stations []FlowStation `json:"stations"`
	FlowTally
}

func (t *FlowTally) add(state string) {
	t.Total++
	switch state {
	case Running, Gates:
		t.Running++
	case Held:
		t.Held++
	case Parked:
		t.Parked++
	case Waiting, "starved":
		t.Waiting++
	default:
		t.Queued++
	}
}

func (t FlowTally) States() string {
	var parts []string
	for _, p := range []struct {
		n    int
		name string
	}{{t.Running, "running"}, {t.Waiting, "waiting"}, {t.Held, "held"}, {t.Parked, "parked"}, {t.Queued, "queued"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.name))
		}
	}
	return strings.Join(parts, ", ")
}

type flowPlace struct{ category, station string }

func FlowByCategory(f Frame) []FlowCategory {
	var order []flowPlace
	at := map[flowPlace]*FlowTally{}
	place := func(category, station, state string, route, routeCategories []string) {
		order = mergePlaces(order, placesOf(route, routeCategories))
		p := flowPlace{flowCategory(category), station}
		if !slices.Contains(order, p) {
			order = append(order, p)
		}
		if at[p] == nil {
			at[p] = &FlowTally{}
		}
		at[p].add(state)
	}
	for _, s := range f.Stories {
		if s.Inbox != "" || s.State == Done || s.State == Cancelled {
			continue
		}
		if s.Station == "" {
			place(kernel.CategoryBacklog, Unplaced, s.State, nil, nil)
			continue
		}
		place(s.FlowCategory, s.Station, s.State, s.Route, s.RouteCategories)
	}
	for _, c := range f.Candidates {
		if c.State == Done || c.State == Cancelled {
			continue
		}
		place(c.FlowCategory, cmp.Or(c.Station, Unplaced), c.State, c.Route, c.RouteCategories)
	}
	out := make([]FlowCategory, 0, len(kernel.FlowCategories))
	for _, category := range kernel.FlowCategories {
		row := FlowCategory{Category: category, Stations: []FlowStation{}}
		for _, p := range order {
			if p.category != category {
				continue
			}
			st := FlowStation{Station: p.station}
			if t := at[p]; t != nil {
				st.FlowTally = *t
			}
			row.Stations = append(row.Stations, st)
			row.Total += st.Total
			row.Running += st.Running
			row.Waiting += st.Waiting
			row.Held += st.Held
			row.Parked += st.Parked
			row.Queued += st.Queued
		}
		out = append(out, row)
	}
	return out
}

func flowCategory(category string) string {
	if slices.Contains(kernel.FlowCategories, category) {
		return category
	}
	return kernel.CategoryBacklog
}

func placesOf(route, routeCategories []string) []flowPlace {
	if len(route) != len(routeCategories) {
		return nil
	}
	out := make([]flowPlace, len(route))
	for i := range route {
		out[i] = flowPlace{flowCategory(routeCategories[i]), route[i]}
	}
	return out
}

func mergePlaces(order, route []flowPlace) []flowPlace {
	at := 0
	for _, p := range route {
		if i := slices.Index(order, p); i >= 0 {
			at = i + 1
			continue
		}
		order = slices.Insert(order, at, p)
		at++
	}
	return order
}

func FlowCategoryLines(rows []FlowCategory) []string {
	out := []string{"flow by category:"}
	for _, r := range rows {
		line := fmt.Sprintf("  %-20s %3d", r.Category, r.Total)
		if states := r.States(); states != "" {
			line += "  " + states
		}
		out = append(out, strings.TrimRight(line, " "))
		for _, st := range r.Stations {
			if st.Total == 0 {
				continue
			}
			line := fmt.Sprintf("    %-18s %3d", st.Station, st.Total)
			if states := st.States(); states != "" {
				line += "  " + states
			}
			out = append(out, line)
		}
	}
	return out
}
