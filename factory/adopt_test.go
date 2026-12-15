package factory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestBuildAdoptionPlanPreservesSchemaOneState(t *testing.T) {
	root := testutil.TempDir(t)
	sourceDir := filepath.Join(root, "source")
	stageDir := filepath.Join(root, "stage")
	state := adoptionTestState(t, filepath.Join(root, "forge"))

	plan, err := buildAdoptionPlan(sourceDir, stageDir, state)
	if err != nil {
		t.Fatal(err)
	}
	if err := blockingAdoptionIssues(plan.Issues); err != nil {
		t.Fatalf("unexpected blocking issue: %v", err)
	}
	if state.Schema != legacyAdoptionSchema {
		t.Fatalf("preview mutated source schema to %d", state.Schema)
	}
	if plan.FromSchema != legacyAdoptionSchema || plan.ToSchema != Schema {
		t.Fatalf("schema transition = %d -> %d", plan.FromSchema, plan.ToSchema)
	}
	if plan.State.Schema != Schema {
		t.Fatalf("staged schema = %d, want %d", plan.State.Schema, Schema)
	}
	if plan.State.Config.Policies["local-review"].Version != "site-local-v1" {
		t.Fatalf("local policy override was not preserved: %#v", plan.State.Config.Policies)
	}
	held := plan.State.Items["held"]
	if held == nil || held.Hold == nil || !strings.Contains(held.Hold.Evidence, "unit failed with missing fixture") {
		t.Fatalf("hold was not preserved: %#v", held)
	}
	// The store seals the staged snapshot (store.seal), then records adoption.
	if len(plan.State.Events) != len(state.Events)+2 || plan.State.Events[len(state.Events)].Operation != OpSeal {
		t.Fatalf("event count = %d, want %d", len(plan.State.Events), len(state.Events)+2)
	}
	last := plan.State.Events[len(plan.State.Events)-1]
	if last.Operation != adoptionOperation || last.Station != adoptionStation {
		t.Fatalf("missing adoption event: %#v", last)
	}
}

func TestBuildAdoptionPlanReportsWrongSchema(t *testing.T) {
	root := testutil.TempDir(t)
	state := adoptionTestState(t, filepath.Join(root, "forge"))
	state.Schema = Schema

	plan, err := buildAdoptionPlan(filepath.Join(root, "source"), filepath.Join(root, "stage"), state)
	if err != nil {
		t.Fatal(err)
	}
	if err := blockingAdoptionIssues(plan.Issues); err == nil {
		t.Fatal("expected schema issue to block adoption")
	}
}

func TestValidateAdoptionDirsRejectsNestedDirectories(t *testing.T) {
	root := testutil.TempDir(t)
	sourceDir := filepath.Join(root, "source")
	stageDir := filepath.Join(sourceDir, "stage")

	if err := validateAdoptionDirs(sourceDir, stageDir); err == nil {
		t.Fatal("expected nested stage directory to be refused")
	}
}

func adoptionTestState(t *testing.T, forgeDir string) *State {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(forgeDir, "proof"), 0700); err != nil {
		t.Fatal(err)
	}
	proof := filepath.Join(forgeDir, "proof", "unit.txt")
	if err := os.WriteFile(proof, []byte("unit failed with missing fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig("representative-old", forgeDir)
	cfg.Policies = map[string]Policy{
		"local-review": {Mode: "approval", PerformerRole: "worker", ReviewerRole: "reviewer", Version: "site-local-v1"},
	}
	cfg.LeaseSeconds = 120
	state := &State{
		Schema:     legacyAdoptionSchema,
		Config:     cfg,
		Authority:  DefaultAuthority(),
		Items:      map[string]*Item{},
		Requests:   map[string]*Request{},
		Candidates: map[string]*Candidate{},
		Goals:      map[string]*Goal{},
	}
	state.Items["active"] = &Item{
		ID:        "active",
		Repo:      "self",
		Station:   "code",
		Performer: "worker",
		Fields:    map[string]string{"intent": "ship a local check", "plan": "edit workflow"},
	}
	state.Items["held"] = &Item{
		ID:      "held",
		Repo:    "self",
		Station: "unit",
		Fields:  map[string]string{"intent": "repair prior regression"},
		Hold: &Hold{
			Station:    "unit",
			Obligation: "unit result evidence",
			Evidence:   "unit failed with missing fixture: " + proof,
			Role:       "worker",
			Recovery:   "resume after adding fixture",
		},
	}
	state.Sequence = 3
	state.Events = []Event{
		{Sequence: 1, Actor: "worker", Operation: "submit", Subject: "active", Station: "plan", Evidence: "intent accepted"},
		{Sequence: 2, Actor: "worker2", Operation: "submit", Subject: "held", Station: "unit", Evidence: "prior work reached unit"},
		{Sequence: 3, Actor: "tester", Operation: "fault", Subject: "held", Station: "unit", Evidence: "unit failed with missing fixture: " + proof},
	}
	return state
}
