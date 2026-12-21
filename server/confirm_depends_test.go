package server_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestDependsOnTagAC1AStoryConfirmedByMCPWaitsForItsTaggedDependencyAsOneConfirmedByTheCLI(t *testing.T) {
	data := actionVolume(t, twoMembers())
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "scout", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	raise := func(title string, tags ...string) string {
		t.Helper()
		r, err := f.NewStory("scout", factory.StoryFile{Title: title, Member: "satelle-2", Category: "feature", Source: "-", Tags: tags,
			Body: "## Description\n" + goodIntent + " " + title + "\n\n## Acceptance criteria\n" + goodCriteria})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	dep := raise("What the others build on")
	viaMCP := raise("Confirmed over MCP", factory.DependsOnTagPrefix+dep)
	viaCLI := raise("Confirmed on the command line", factory.DependsOnTagPrefix+dep)
	if _, err := f.ConfirmStory("bob", viaCLI); err != nil {
		t.Fatal(err)
	}
	if err := gate.Intake(t.Context(), f, "", viaCLI); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	out := e.ok(e.writeToken(bob.Subject), "confirm_story", map[string]any{"factory": readFactory, "id": viaMCP})
	if out["id"] != viaMCP || out["station"] == "" {
		t.Fatalf("AC1: confirm_story answered %v", out)
	}
	s := snapshot(t, data)
	mcp, cli := s.Items[viaMCP], s.Items[viaCLI]
	if start := s.Policy.Workflows[mcp.Workflow].Start; mcp.Station == "" || mcp.Station != start || cli.Station != start {
		t.Fatalf("AC1: confirmed over MCP at %q, on the command line at %q", mcp.Station, cli.Station)
	}
	for id, it := range map[string]*factory.Item{viaMCP: mcp, viaCLI: cli} {
		if got := s.Dependencies(id); !slices.Equal(got, []string{dep}) {
			t.Fatalf("AC1: %s depends on %v, want %s", id, got, dep)
		}
		w := s.DependencyWait(it)
		if w == nil || !slices.Equal(w.WaitsFor, []string{dep}) || w.Cause != factory.DependencyWaitCause([]string{dep}) {
			t.Fatalf("AC1: %s at %s does not wait for %s: %+v", id, it.Station, dep, w)
		}
	}
}
