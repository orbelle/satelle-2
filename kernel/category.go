package kernel

import (
	"fmt"
	"slices"
	"strings"
)

const (
	CategoryBacklog         = "backlog"
	CategoryPlan            = "plan"
	CategoryCode            = "code"
	CategoryTest            = "test"
	CategoryApproved        = "approved"
	CategoryMerge           = "merge"
	CategoryIntegrationTest = "integration test"
	CategoryRelease         = "release"
)

var FlowCategories = []string{CategoryBacklog, CategoryPlan, CategoryCode, CategoryTest, CategoryApproved,
	CategoryMerge, CategoryIntegrationTest, CategoryRelease}

func (f Flow) Category(name string) string {
	st, ok := f.Stations[name]
	if !ok {
		return ""
	}
	if st.Category != "" {
		return st.Category
	}
	return f.DefaultCategory(name)
}

func (f Flow) DefaultCategory(name string) string {
	st := f.Stations[name]
	switch st.Action {
	case "select":
		return CategoryApproved
	case "merge":
		return CategoryMerge
	case "isolate":
		return CategoryIntegrationTest
	case "land", "run", "apply":
		return CategoryRelease
	case "rebase":
		return CategoryTest
	}
	next, hasNext := f.Stations[st.Next]
	switch {
	case st.Terminal, st.Command != "" && hasNext && next.Action == "apply":
		return CategoryRelease
	case st.Wait != "":
		return CategoryApproved
	case st.Performed() && st.Worktree:
		return CategoryCode
	case st.Performed():
		return CategoryPlan
	case name == f.Start:
		return CategoryBacklog
	}
	return CategoryTest
}

func diagnoseCategory(file, loc string, st Station) Diagnostics {
	if st.Category == "" || slices.Contains(FlowCategories, st.Category) {
		return nil
	}
	return Diagnostics{diagnostic(file, loc+".category", fmt.Sprintf("unknown category %q", st.Category),
		"flow could not place the station's items in the fixed order",
		"use one of: "+strings.Join(FlowCategories, ", "))}
}

func diagnoseDefaultCategories(file string, f Flow) Diagnostics {
	var parts []string
	for _, name := range stationNames(f.Stations) {
		if f.Stations[name].Category == "" {
			parts = append(parts, fmt.Sprintf("%s %q", name, f.DefaultCategory(name)))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return Diagnostics{warning(file, "stations.category",
		fmt.Sprintf("default-category: %d stations declare no category and take their action's default: %s", len(parts), strings.Join(parts, ", ")),
		"flow shows each of them under its default category",
		"declare category on each station ("+strings.Join(FlowCategories, ", ")+"), or accept this advisory")}
}
