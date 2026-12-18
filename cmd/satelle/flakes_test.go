package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4StatusListsEachTestsFlakesMostFrequentFirst(t *testing.T) {
	repo := testutil.TempDir(t)
	project := filepath.Join(repo, ".satelle")
	runtime := filepath.Join(project, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"app\"\n[members.self]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "unit", Stations: map[string]kernel.Station{
		"unit": {Gates: []string{"unit"}, Next: "done", Failure: "unit", Rounds: 3}, "done": {Terminal: true}}}
	revision := strings.Repeat("c4", 20)
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Mode: kernel.Enforce, Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
		return p, revision, nil
	}); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, tests := range [][]string{{"TestA"}, {"TestB", "TestA"}} {
		story, err := f.NewStory("bob", factory.StoryFile{Title: "flaky " + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		confirmed(t, f, story.ID)
		var findings []factory.Finding
		for _, name := range tests {
			findings = append(findings, factory.Finding{ID: "unit:flake", Location: "example.org/m/x", Test: name, Flake: true, Text: name + " flaked"})
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		r := factory.CheckResult{Kind: "check", Gate: "unit", Mode: kernel.Enforce, Result: "pass", Policy: revision, Output: sum,
			GateDigest: factory.BlobDigest([]byte("unit")), Findings: findings}
		if err := f.RecordChecks(s, story.ID, []factory.CheckResult{r}); err != nil {
			t.Fatal(err)
		}
	}
	text, j := statusOf(t, f, project)
	fl, _ := j["flow"].(map[string]any)
	flakes, _ := fl["flakes"].([]any)
	if fl["flake_window"] != "7d" || len(flakes) != 2 {
		t.Fatalf("AC4: status --json flow: %v", j["flow"])
	}
	first, _ := flakes[0].(map[string]any)
	second, _ := flakes[1].(map[string]any)
	if first["test"] != "TestA" || first["count"] != 2.0 || first["package"] != "example.org/m/x" || second["test"] != "TestB" || second["count"] != 1.0 {
		t.Fatalf("AC4: flakes %v", flakes)
	}
	a, b := strings.Index(text, "2  example.org/m/x TestA (unit)"), strings.Index(text, "1  example.org/m/x TestB (unit)")
	if !strings.Contains(text, "flaky tests over 7d") || a < 0 || b < a {
		t.Fatalf("AC4: status text:\n%s", text)
	}
}
