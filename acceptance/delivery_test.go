package acceptance_test

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// These modules are a disposable application's inputs. Its trusted local
// adapter actually loads and combines files from the product's fresh checkout.
// Shape-only unit checks cannot detect a negative combined quantity or an
// interaction between two independently valid features.
type deliveryModule struct {
	Feature   string
	Quantity  int
	Enabled   bool
	Conflicts string
}

type deliveryFixtureRunner struct {
	unavailable bool
	inputs      []factory.RunInput
	observed    []map[string]string
}

func (*deliveryFixtureRunner) Identity() string { return "disposable-module-application-v1" }

func (r *deliveryFixtureRunner) Run(input factory.RunInput) (factory.RunResult, error) {
	r.inputs = append(r.inputs, input)
	if r.unavailable {
		return factory.RunResult{}, errors.New("fixture test infrastructure unavailable")
	}
	files := map[string]string{}
	modules := map[string]deliveryModule{}
	err := filepath.WalkDir(input.Directory, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(input.Directory, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(relative)] = string(data)
		var module deliveryModule
		if err := json.Unmarshal(data, &module); err != nil {
			return err
		}
		modules[module.Feature] = module
		return nil
	})
	if err != nil {
		return factory.RunResult{}, err
	}
	r.observed = append(r.observed, files)
	result := factory.RunResult{Passed: true, Evidence: "loaded application files: " + deliveryDigest(files)}
	for _, module := range modules {
		if module.Quantity < 0 {
			result.Passed = false
			result.Evidence += "; application rejected negative quantity for " + module.Feature
		}
		if module.Conflicts != "" {
			if _, present := modules[module.Conflicts]; present {
				result.Passed = false
				result.Evidence += "; application feature interaction: " + module.Feature + "/" + module.Conflicts
			}
		}
		if module.Enabled {
			result.Behaviors = append(result.Behaviors, module.Feature)
		}
	}
	sort.Strings(result.Behaviors)
	if input.Kind == "objective" {
		for _, requirement := range input.Requirements {
			if !modules[requirement].Enabled {
				result.Passed = false
				result.Evidence += "; missing original behavior " + requirement
			}
		}
	}
	return result, nil
}

func deliveryDigest(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func deliveryNewFactory(t *testing.T, customize func(*factory.Config)) (*factory.Factory, *deliveryFixtureRunner) {
	t.Helper()
	cfg := factory.DefaultConfig("disposable-delivery", testutil.TempDir(t))
	if customize != nil {
		customize(&cfg)
	}
	f, err := factory.Create(filepath.Join(testutil.TempDir(t), "authority"), cfg, factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	runner := &deliveryFixtureRunner{}
	f.Runner = runner
	return f, runner
}

func deliveryDo(t *testing.T, f *factory.Factory, actor string, command factory.Command) factory.Result {
	t.Helper()
	result, err := f.Do(actor, command)
	if err != nil {
		t.Fatalf("%s %s(%s): %v", actor, command.Op, command.ID, err)
	}
	return result
}

func deliveryRefuse(t *testing.T, f *factory.Factory, actor string, command factory.Command) {
	t.Helper()
	if _, err := f.Do(actor, command); err == nil {
		t.Fatalf("%s %s(%s) unexpectedly permitted", actor, command.Op, command.ID)
	}
}

func deliverySnapshot(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	state, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func deliveryApprove(t *testing.T, f *factory.Factory, id string, module deliveryModule) {
	t.Helper()
	state := deliverySnapshot(t, f)
	if state.Items[id] == nil {
		deliveryDo(t, f, "worker", factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "implement " + module.Feature}})
		item := deliverySnapshot(t, f).Items[id]
		deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: id, Station: item.Station})
	}
	item := deliverySnapshot(t, f).Items[id]
	data, err := json.Marshal(module)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{id + ".json": string(data)}
	deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: id, Station: item.Station, Files: files})
	// Execute the fixture's real unit boundary: parse and validate module
	// shape independently of combined application behavior.
	var parsed deliveryModule
	if err := json.Unmarshal(data, &parsed); err != nil || parsed.Feature == "" {
		t.Fatal("invalid module unit fixture", err)
	}
	item = deliverySnapshot(t, f).Items[id]
	deliveryDo(t, f, "worker", factory.Command{
		Op: "advance", ID: id, Station: item.Station,
		Fields: map[string]string{"result": "pass"}, Evidence: "JSON module shape checked: " + deliveryDigest(files),
	})
	item = deliverySnapshot(t, f).Items[id]
	deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: id, Station: item.Station})
	item = deliverySnapshot(t, f).Items[id]
	deliveryDo(t, f, "reviewer", factory.Command{Op: "advance", ID: id, Station: item.Station, Revision: item.Revision})
}

func deliveryGoal(t *testing.T, f *factory.Factory, id string, items []string, coverage map[string]string) {
	t.Helper()
	var requirements []string
	for requirement := range coverage {
		requirements = append(requirements, requirement)
	}
	deliveryDo(t, f, "operator", factory.Command{
		Op: "goal", ID: id, Fields: map[string]string{"objective": "A complete working purchase application"},
		Items: items, Options: requirements, Files: coverage,
	})
}

func deliveryBuild(t *testing.T, f *factory.Factory, id string, items ...string) *factory.Candidate {
	t.Helper()
	return deliveryDo(t, f, "scheduler", factory.Command{Op: "build", ID: id, Items: items}).Candidate
}

func TestG10(t *testing.T) {
	f, runner := deliveryNewFactory(t, func(cfg *factory.Config) {
		cfg.Flow.Stations["implement"] = cfg.Flow.Stations["code"]
		delete(cfg.Flow.Stations, "code")
		plan := cfg.Flow.Stations["plan"]
		plan.Next = "implement"
		cfg.Flow.Stations["plan"] = plan
		for i, required := range cfg.Flow.Required {
			if required == "code" {
				cfg.Flow.Required[i] = "implement"
			}
		}
	})
	deliveryApprove(t, f, "cart", deliveryModule{Feature: "cart", Quantity: 2, Enabled: true})
	deliveryApprove(t, f, "shipping", deliveryModule{Feature: "shipping", Quantity: 1, Enabled: true})
	deliveryApprove(t, f, "tax", deliveryModule{Feature: "tax", Quantity: -1, Enabled: true})
	deliveryGoal(t, f, "purchase", []string{"cart", "shipping"}, map[string]string{"cart": "cart", "shipping": "shipping"})
	bad := deliveryBuild(t, f, "first", "tax", "shipping", "cart")
	deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: bad.ID})
	deliveryRefuse(t, f, "tester", factory.Command{Op: "integrate", ID: bad.ID})
	state := deliverySnapshot(t, f)
	held := state.Candidates[bad.ID]
	if held.Diagnosis != "isolated" || len(held.Isolated) != 1 || held.Isolated[0] != "tax" {
		t.Fatalf("culprit not proved: %+v", held)
	}
	tax := state.Items["tax"]
	if tax.Station != "implement" || tax.ApprovedBy != "" || tax.Proposal != "" || tax.UnitRevision != "" {
		t.Fatalf("proven culprit was not returned to configured coding station: %+v", tax)
	}
	if len(held.Runs) != 5 || len(runner.observed) != 5 {
		t.Fatalf("expected full set, three actual singleton runs and passing remainder: %+v", held.Runs)
	}
	for _, probe := range held.Runs {
		if probe.ArtifactDigest == "" || probe.Evidence == "" {
			t.Fatalf("subset evidence is missing: %+v", probe)
		}
	}
	deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: bad.ID})
	deliveryRefuse(t, f, "scheduler", factory.Command{Op: "build", ID: "unapproved-tax", Items: []string{"tax", "cart"}})

	good := deliveryBuild(t, f, "remainder", "shipping", "cart")
	if good.ArtifactDigest == bad.ArtifactDigest {
		t.Fatal("rebuild did not produce a different artifact")
	}
	deliveryRefuse(t, f, "tester", factory.Command{Op: "integrate", ID: good.ID, Evidence: held.Runs[0].Evidence})
	deliveryRefuse(t, f, "tester", factory.Command{Op: "integrate", ID: good.ID, Revision: bad.ArtifactDigest})
	deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: good.ID})
	deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: good.ID, Revision: good.ArtifactDigest})
	deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: good.ID})
	deliveryDo(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: good.ID})
	released := deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: good.ID}).Candidate
	deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: good.ID})
	state = deliverySnapshot(t, f)
	releases := 0
	for _, event := range state.Events {
		if event.Operation == "release" {
			releases++
		}
	}
	if releases != 1 {
		t.Fatalf("publication is not idempotent: %d release events", releases)
	}
	published, err := os.ReadFile(released.ReleasePath)
	if err != nil || !bytes.Equal(published, good.Artifact) {
		t.Fatal("published artifact differs from exact tested bytes", err)
	}
	sum := sha256.Sum256(published)
	if hex.EncodeToString(sum[:]) != good.ArtifactDigest {
		t.Fatal("published artifact digest is unverifiable")
	}
	reader := tar.NewReader(bytes.NewReader(published))
	actual := map[string]string{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		actual[header.Name] = string(data)
	}
	if deliveryDigest(actual) != deliveryDigest(good.Files) || len(actual) != 2 {
		t.Fatalf("release did not contain exactly the integrated files: %v", actual)
	}
	// Corrected code must traverse unit/proposal/new approval; the prior
	// approval cannot certify the replacement revision.
	oldRevision := tax.Revision
	item := deliverySnapshot(t, f).Items["tax"]
	data, _ := json.Marshal(deliveryModule{Feature: "tax", Quantity: 1, Enabled: true})
	deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: "tax", Station: item.Station, Files: map[string]string{"tax.json": string(data)}})
	deliveryRefuse(t, f, "reviewer", factory.Command{Op: "advance", ID: "tax", Station: "approve", Revision: oldRevision})
	deliveryRefuse(t, f, "scheduler", factory.Command{Op: "build", ID: "premature-correction", Items: []string{"tax"}})
	item = deliverySnapshot(t, f).Items["tax"]
	deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: "tax", Station: item.Station, Fields: map[string]string{"result": "pass"}, Evidence: "corrected module shape checked"})
	item = deliverySnapshot(t, f).Items["tax"]
	deliveryDo(t, f, "worker", factory.Command{Op: "advance", ID: "tax", Station: item.Station})
	item = deliverySnapshot(t, f).Items["tax"]
	deliveryRefuse(t, f, "reviewer", factory.Command{Op: "advance", ID: "tax", Station: item.Station, Revision: oldRevision})
	deliveryDo(t, f, "reviewer", factory.Command{Op: "advance", ID: "tax", Station: item.Station, Revision: item.Revision})
	deliveryBuild(t, f, "corrected", "tax", "cart", "shipping")
}

func TestG11(t *testing.T) {
	t.Run("interaction", func(t *testing.T) {
		f, runner := deliveryNewFactory(t, nil)
		deliveryApprove(t, f, "cart", deliveryModule{Feature: "cart", Quantity: 1, Enabled: true, Conflicts: "coupon"})
		deliveryApprove(t, f, "coupon", deliveryModule{Feature: "coupon", Quantity: 1, Enabled: true})
		deliveryGoal(t, f, "purchase", []string{"cart"}, map[string]string{"cart": "cart"})
		candidate := deliveryBuild(t, f, "interacting", "cart", "coupon")
		deliveryRefuse(t, f, "tester", factory.Command{Op: "integrate", ID: candidate.ID})
		state := deliverySnapshot(t, f)
		held := state.Candidates[candidate.ID]
		if held.Diagnosis != "interaction" || len(held.Isolated) != 0 || len(held.Runs) != 3 {
			t.Fatalf("interaction was guessed away: %+v", held)
		}
		if !held.Runs[1].Passed || !held.Runs[2].Passed || len(runner.observed[1]) != 1 || len(runner.observed[2]) != 1 {
			t.Fatal("individual changes were not actually tested independently")
		}
		for _, item := range state.Items {
			if item.Station != "done" || item.ApprovedBy == "" {
				t.Fatal("an interaction arbitrarily blamed a story")
			}
		}
		deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
		recovered := deliveryBuild(t, f, "noninteracting", "cart")
		deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: recovered.ID})
		deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: recovered.ID})
		deliveryDo(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: recovered.ID})
		deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: recovered.ID})
	})
	t.Run("infrastructure", func(t *testing.T) {
		f, runner := deliveryNewFactory(t, nil)
		deliveryApprove(t, f, "cart", deliveryModule{Feature: "cart", Quantity: 1, Enabled: true})
		deliveryGoal(t, f, "purchase", []string{"cart"}, map[string]string{"cart": "cart"})
		candidate := deliveryBuild(t, f, "infra", "cart")
		runner.unavailable = true
		deliveryRefuse(t, f, "tester", factory.Command{Op: "integrate", ID: candidate.ID})
		state := deliverySnapshot(t, f)
		held := state.Candidates[candidate.ID]
		if held.Diagnosis != "infrastructure" || len(held.Isolated) != 0 || state.Items["cart"].Station != "done" {
			t.Fatalf("infrastructure failure blamed a change: %+v", held)
		}
		deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
		runner.unavailable = false
		deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
		deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: candidate.ID})
		deliveryDo(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID})
		deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
	})
}

func TestG12(t *testing.T) {
	t.Run("cancelled-sole-coverage", func(t *testing.T) {
		f, _ := deliveryNewFactory(t, nil)
		deliveryApprove(t, f, "cart", deliveryModule{Feature: "cart", Quantity: 1, Enabled: true})
		deliveryApprove(t, f, "shipping", deliveryModule{Feature: "shipping", Quantity: 1, Enabled: true})
		deliveryGoal(t, f, "purchase", []string{"cart", "shipping"}, map[string]string{"cart": "cart", "shipping": "shipping"})
		deliveryDo(t, f, "operator", factory.Command{Op: "cancel", ID: "shipping", Evidence: "decomposition mistakenly dropped required shipping"})
		candidate := deliveryBuild(t, f, "cancelled-child", "cart")
		deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: candidate.ID})
		deliveryRefuse(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID})
		deliveryRefuse(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
		deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
		deliveryRefuse(t, f, "operator", factory.Command{Op: "goal", ID: "purchase", Fields: map[string]string{"objective": "only cart now"}, Items: []string{"cart"}, Options: []string{"cart"}, Files: map[string]string{"cart": "cart"}})
		if deliverySnapshot(t, f).Goals["purchase"].Closed {
			t.Fatal("cancelled coverage silently closed the original objective")
		}
	})
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprintf("integrated-behavior-complete-%t", complete), func(t *testing.T) {
			f, runner := deliveryNewFactory(t, nil)
			deliveryApprove(t, f, "cart", deliveryModule{Feature: "cart", Quantity: 1, Enabled: true})
			deliveryApprove(t, f, "shipping", deliveryModule{Feature: "shipping", Quantity: 1, Enabled: complete})
			deliveryGoal(t, f, "purchase", []string{"cart", "shipping"}, map[string]string{"cart": "cart", "shipping": "shipping"})
			candidate := deliveryBuild(t, f, "all-children-successful", "cart", "shipping")
			deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: candidate.ID})
			for _, item := range deliverySnapshot(t, f).Items {
				if item.Station != "done" || item.ApprovedBy == "" {
					t.Fatal("fixture did not close every child successfully")
				}
			}
			deliveryRefuse(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
			deliveryRefuse(t, f, "worker", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID})
			deliveryRefuse(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID, Evidence: "all children green"})
			if !complete {
				deliveryRefuse(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID})
				deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
				deliveryRefuse(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
				if deliverySnapshot(t, f).Goals["purchase"].Validation != nil {
					t.Fatal("missing integrated behavior acquired successful evidence")
				}
				missing := deliverySnapshot(t, f).Items["shipping"]
				deliveryDo(t, f, "evaluator", factory.Command{
					Op: "rework", ID: "shipping", Revision: missing.Revision,
					Evidence: "independent outcome run proved required shipping behavior absent; explicitly correct this module",
				})
				deliveryRefuse(t, f, "scheduler", factory.Command{Op: "build", ID: "unapproved-objective-repair", Items: []string{"cart", "shipping"}})
				deliveryApprove(t, f, "shipping", deliveryModule{Feature: "shipping", Quantity: 1, Enabled: true})
				corrected := deliveryBuild(t, f, "original-objective-repaired", "cart", "shipping")
				deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: corrected.ID})
				deliveryDo(t, f, "tester", factory.Command{Op: "integrate", ID: corrected.ID})
				deliveryDo(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: corrected.ID})
				deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: corrected.ID})
				deliveryDo(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
				goal := deliverySnapshot(t, f).Goals["purchase"]
				if !goal.Closed || goal.Candidate != corrected.ID || len(goal.Requirements) != 2 {
					t.Fatal("repair narrowed or failed to close the original objective")
				}
				return
			}
			deliveryDo(t, f, "evaluator", factory.Command{Op: "validate", ID: "purchase", Revision: candidate.ID})
			if runner.inputs[len(runner.inputs)-1].Kind != "objective" || !strings.Contains(runner.inputs[len(runner.inputs)-1].Objective, "complete") {
				t.Fatal("independent runner never received original objective")
			}
			deliveryRefuse(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
			deliveryDo(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
			deliveryDo(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
			deliveryDo(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
			goal := deliverySnapshot(t, f).Goals["purchase"]
			if !goal.Closed || goal.Validation.Actor != "evaluator" || len(goal.Validation.Behaviors) != 2 {
				t.Fatalf("original objective was not independently closed: %+v", goal)
			}
			// A negative control after closure still invalidates current
			// completion and cannot reuse the historical positive verdict.
			deliveryDo(t, f, "operator", factory.Command{Op: "cancel", ID: "shipping", Evidence: "invalidate required approval"})
			deliveryRefuse(t, f, "evaluator", factory.Command{Op: "close", ID: "purchase"})
			deliveryRefuse(t, f, "publisher", factory.Command{Op: "release", ID: candidate.ID})
			if deliverySnapshot(t, f).Goals["purchase"].Closed {
				t.Fatal("cancellation retained a stale current-completion flag")
			}
		})
	}
}
