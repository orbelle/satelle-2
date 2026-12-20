package frame_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func trainLedger(t *testing.T) (*factory.State, map[string]string) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	delivery := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Role: "developer", Agent: "claude", Worktree: true, Next: "unit"},
		"unit": {Gates: []string{"unit"}, Next: "update"}, "update": {Action: "rebase", Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"}, "done": {Terminal: true}}}
	release := kernel.Flow{Name: "release", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "approved-prs", Stations: map[string]kernel.Station{
		"approved-prs":      {Action: "select", Select: kernel.Selection{Kind: "story", Workflow: "delivery", Station: "approved", Min: 1, Max: 5}, Next: "merge-candidate"},
		"merge-candidate":   {Action: "merge", Next: "integration-tests"},
		"integration-tests": {Action: "isolate", Next: "release"},
		"release":           {Action: "land", Command: "land", Next: "done"},
		"done":              {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": delivery, "release": release}}
		p.Name, p.Mode = "app", kernel.Observe
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("c0", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, title := range []string{"approved", "unit", "update", "code", "backlog"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids[title] = r.ID
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for station, id := range ids {
		s.Items[id].Station = station
	}
	for id, station := range map[string]string{"cnd_aaaaaaaa": "integration-tests", "cnd_bbbbbbbb": "merge-candidate"} {
		s.Items[id] = &factory.Item{ID: id, Kind: "candidate", Member: "self", Workflow: "release", Station: station,
			Train: &factory.Train{Stories: []string{ids["approved"]}}}
		s.Events = append(s.Events, factory.Event{Sequence: uint64(len(s.Events) + 1), Operation: factory.OpTrainOpen, Subject: id,
			Hash: "sha256:" + strings.Repeat("c", 64)})
	}
	return s, ids
}

func TestAC5TheIntegrationTestsStationsCandidatesCountUnderIntegrationTest(t *testing.T) {
	s, _ := trainLedger(t)
	f := frame.Build(s, frame.Settings{Now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	at := map[string]frame.Candidate{}
	for _, c := range f.Candidates {
		at[c.Station] = c
	}
	if c := at["integration-tests"]; c.FlowCategory != kernel.CategoryIntegrationTest ||
		!slices.Equal(c.Route, []string{"approved-prs", "merge-candidate", "integration-tests", "release", "done"}) ||
		!slices.Equal(c.RouteCategories, []string{"approved", "merge", "integration test", "release", "release"}) {
		t.Fatalf("AC5: the integration-tests candidate in status --json: %+v", c)
	}
	rows := frame.FlowByCategory(f)
	var names []string
	for _, r := range rows {
		names = append(names, r.Category)
	}
	if !slices.Equal(names, kernel.FlowCategories) {
		t.Fatalf("AC5: categories %q", names)
	}
	byCategory := map[string]frame.FlowCategory{}
	for _, r := range rows {
		byCategory[r.Category] = r
	}
	it := byCategory[kernel.CategoryIntegrationTest]
	if it.Total != 1 || len(it.Stations) != 1 || it.Stations[0].Station != "integration-tests" || it.Stations[0].Total != 1 {
		t.Fatalf("AC5: integration test row %+v", it)
	}
	for category, want := range map[string]int{"backlog": 1, "plan": 0, "code": 1, "test": 2, "approved": 1, "merge": 1, "integration test": 1, "release": 0} {
		if got := byCategory[category].Total; got != want {
			t.Errorf("AC5: %s counts %d, want %d", category, got, want)
		}
	}
	var test []string
	for _, st := range byCategory["test"].Stations {
		test = append(test, st.Station)
	}
	if !slices.Equal(test, []string{"unit", "update"}) {
		t.Errorf("AC5: test stations %q are not in route order", test)
	}
	var release []string
	for _, st := range byCategory["release"].Stations {
		release = append(release, st.Station)
	}
	if !slices.Equal(release, []string{"release", "done"}) {
		t.Errorf("AC5: release stations %q", release)
	}
}
