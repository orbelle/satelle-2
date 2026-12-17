package main

import (
	"context"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC8DoctorMeasuresTheLargestOpenStartEachAgentCanTake(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	pol, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	pol.Agents = map[string]kernel.Agent{
		"claude": {Harness: "claude", Family: "anthropic", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"claude", "{prompt}"}},
		"gemini": {Harness: "agy", Family: "google", SuitedTo: []string{"review"}, MaxRisk: "high", Launch: []string{"agy", "{prompt}"}},
	}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code": {Task: "code", Skill: "coder", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}
	item := func(id, description string, done bool) *factory.Item {
		return &factory.Item{ID: id, Kind: "story", Workflow: "delivery", Member: "satelle-2", Station: "code", Done: done,
			Fields: map[string]string{"title": id, "description": description}}
	}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_small": item("sto_small", "small", false),
		"sto_large": item("sto_large", strings.Repeat("large ", 4000), false),
		"sto_done":  item("sto_done", strings.Repeat("finished ", 9000), true),
	}}
	starts := startSamples(context.Background(), repo, &factory.Factory{Dir: t.TempDir()}, pol, s)
	got, ok := starts["claude"]
	if !ok || got.Item != "sto_large" || got.Station != "code" || got.Start.Total < 24000 || got.Start.Total > 40000 {
		t.Fatalf("claude's largest open start: %+v", got)
	}
	parts := map[string]int{}
	for _, p := range got.Start.Parts {
		parts[p.Name] = p.Bytes
	}
	if parts[kernel.PartConstitution] <= 0 || parts[kernel.PartSkill] <= 0 || parts[kernel.PartStory] < 24000 {
		t.Fatalf("by part: %+v", got.Start.Parts)
	}
	if _, ok := starts["gemini"]; ok {
		t.Fatalf("gemini cannot take the code station: %+v", starts)
	}
}

func TestAC8DoctorMeasuresThePerformerStartAtAnUnpresentedJudgedStation(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	pol, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	pol.Agents = map[string]kernel.Agent{
		"claude": {Harness: "claude", Family: "anthropic", SuitedTo: []string{"code"}, MaxRisk: "high", Launch: []string{"claude", "{prompt}"}},
		"gemini": {Harness: "agy", Family: "google", SuitedTo: []string{"review"}, MaxRisk: "high", Launch: []string{"agy", "{prompt}"}},
	}
	pol.Gates = map[string]kernel.Gate{"cold-review": {Kind: "judge", Roster: "review"}}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code": {Task: "code", Skill: "coder", Worktree: true, Gates: []string{"cold-review"}, Next: "done"}, "done": {Terminal: true}}}}
	s := &factory.State{Items: map[string]*factory.Item{
		"sto_open": {ID: "sto_open", Kind: "story", Workflow: "delivery", Member: "satelle-2", Station: "code",
			Fields: map[string]string{"title": "sto_open", "description": strings.Repeat("open ", 4000)}},
	}}
	starts := startSamples(context.Background(), repo, &factory.Factory{Dir: t.TempDir()}, pol, s)
	got, ok := starts["claude"]
	if !ok || got.Item != "sto_open" || got.Station != "code" || got.Start.Total < 20000 {
		t.Fatalf("claude's performer start at the unpresented judged station: %+v", starts)
	}
	if _, ok := starts["gemini"]; ok {
		t.Fatalf("no review start before a presentation: %+v", starts)
	}
}
