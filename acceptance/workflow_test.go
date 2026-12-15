package acceptance_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestG02(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workflow.json")
	bad := kernel.Flow{
		Start:    "intake",
		Required: []string{"hold"},
		Stations: map[string]kernel.Station{
			"intake":      {Next: "plan", Checks: []kernel.Check{{Field: "intent", Op: "present"}}},
			"plan":        {Next: "done"},
			"done":        {},
			"hold":        {},
			"unused":      {Next: "unused-done"},
			"unused-done": {},
		},
	}
	writeFlow(t, path, bad)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	loaded := readFlow(t, path)
	diags := kernel.Diagnose(path, loaded)
	if len(diags.Errors()) == 0 {
		t.Fatal("defective workflow was accepted")
	}
	errText := diags.Errors().Error()
	for _, want := range []string{path + ":flow.required[0]", "required station \"hold\" is not reachable", "consequence:", "repair:"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("blocking diagnostic missing %q:\n%s", want, errText)
		}
	}
	if strings.Contains(errText, "unused") {
		t.Fatalf("unused route was reported as a blocking production failure:\n%s", errText)
	}
	if len(diags.Warnings()) == 0 || !strings.Contains(diags.Warnings().Error(), "unused") {
		t.Fatalf("unused route was not distinguished as advisory: %v", diags.Warnings())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("diagnostics edited the workflow file")
	}

	repaired := loaded
	plan := repaired.Stations["plan"]
	plan.Failure = "hold"
	repaired.Stations["plan"] = plan
	writeFlow(t, path, repaired)
	if err := kernel.Validate(path, readFlow(t, path)); err != nil {
		t.Fatalf("explicitly repaired workflow was not accepted: %v", err)
	}
}

func writeFlow(t *testing.T, path string, flow kernel.Flow) {
	t.Helper()
	data, err := json.MarshalIndent(flow, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFlow(t *testing.T, path string) kernel.Flow {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var flow kernel.Flow
	if err := json.Unmarshal(data, &flow); err != nil {
		t.Fatal(err)
	}
	return flow
}
