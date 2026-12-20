package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3TheFactoryPageShowsOneFlowRowPerCategoryInTheFixedOrderEachExpandingToItsStationsInRouteOrder(t *testing.T) {
	route := []string{"backlog", "code", "unit", "update", "approval", "approved", "done"}
	categories := []string{"backlog", "code", "test", "test", "test", "approved", "release"}
	story := func(id, station, state string) frame.Story {
		return frame.Story{ID: id, Station: station, State: state, Route: route, RouteCategories: categories,
			FlowCategory: categories[slices.Index(route, station)]}
	}
	f := frame.Frame{
		Stories: []frame.Story{story("sto_1", "approval", "running"), story("sto_2", "unit", "waiting"), story("sto_3", "approval", "queued"),
			story("sto_4", "code", "held"), story("sto_5", "backlog", "queued"), {ID: "sto_6", State: "done", Station: "done", Route: route}},
		Candidates: []frame.Candidate{{ID: "cnd_1", Workflow: "release", Station: "integration-tests", State: "running",
			Route: []string{"approved-prs", "merge-candidate", "integration-tests", "release", "done"}, FlowCategory: kernel.CategoryIntegrationTest,
			RouteCategories: []string{"approved", "merge", "integration test", "release", "release"}}},
	}
	flow := panel(t, renderFactory(t, FactoryOf("home", f, time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC))), "flow")
	if !strings.Contains(flow, "<h2>Flow by category</h2>") {
		t.Fatalf("AC3: the flow panel heading:\n%s", flow)
	}
	row := regexp.MustCompile(`(?s)<tr class="flow-category"><td class="name">(?:<details><summary>)?([a-z ]+?)(?:</summary>(.*?)</details>)?</td><td class="num">(\d+)</td><td class="bar tone-([a-z]+)" aria-hidden="true">(.*?)</td><td>(.*?)</td></tr>`)
	rows := row.FindAllStringSubmatch(flow, -1)
	var order []string
	got := map[string][]string{}
	for _, r := range rows {
		order = append(order, r[1])
		got[r[1]] = r
	}
	if !slices.Equal(order, kernel.FlowCategories) {
		t.Fatalf("AC3: rows %q, want %q:\n%s", order, kernel.FlowCategories, flow)
	}
	for category, want := range map[string]struct{ items, tone, states string }{
		"backlog": {"1", ToneWaiting, "1 queued"}, "plan": {"0", ToneNeutral, emptyCell}, "code": {"1", ToneHeld, "1 held"},
		"test": {"3", ToneRunning, "1 running, 1 waiting, 1 queued"}, "approved": {"0", ToneNeutral, emptyCell},
		"merge": {"0", ToneNeutral, emptyCell}, "integration test": {"1", ToneRunning, "1 running"}, "release": {"0", ToneNeutral, emptyCell},
	} {
		r := got[category]
		if r[3] != want.items || r[4] != want.tone || r[6] != want.states {
			t.Errorf("AC3: %s row items %s tone %s states %q, want %+v", category, r[3], r[4], r[6], want)
		}
		if bar := strings.Count(r[5], "█"); want.items == "0" && bar != 0 || want.items != "0" && bar == 0 {
			t.Errorf("AC3: %s row load %q", category, r[5])
		}
	}
	if strings.Count(got["test"][5], "█") != flowBar {
		t.Errorf("AC3: the fullest category's load is not the full bar: %q", got["test"][5])
	}
	station := regexp.MustCompile(`<li class="tone-[a-z]+"><span class="name">([a-z-]+)</span> <span class="num">(\d+)</span>`)
	var stations []string
	for _, m := range station.FindAllStringSubmatch(got["test"][2], -1) {
		stations = append(stations, m[1]+" "+m[2])
	}
	if !slices.Equal(stations, []string{"unit 1", "update 0", "approval 2"}) {
		t.Errorf("AC3: the test row expands to %q, want its stations in route order", stations)
	}
	stations = nil
	for _, m := range station.FindAllStringSubmatch(got["integration test"][2], -1) {
		stations = append(stations, m[1]+" "+m[2])
	}
	if !slices.Equal(stations, []string{"integration-tests 1"}) {
		t.Errorf("AC3: the integration test row expands to %q", stations)
	}
}
